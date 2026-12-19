package askx

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync"

	tn "github.com/muthuishere/toolnexus/golang"
)

// errBudgetExceeded aborts the ToolNexus run from a hook once a limit of the run tree is spent.
var errBudgetExceeded = errors.New("budget exceeded")

// errLedger aborts the run when the ledger cannot be read or written. A call that cannot be
// counted cannot be held to a budget, so it stops (exit 5) rather than run unmetered.
var errLedger = errors.New("budget ledger unavailable")

// meterConfig is what a meter is held to and where it writes.
type meterConfig struct {
	home   string // the askx home; the ledger is $ASKX_HOME/runs/RUN_ID.ledger
	runID  string
	call   string
	parent string
	// tokens and usd are the limits of this call; 0 means none. For the top run they are the
	// limits of the tree and are written to its ledger. For a call that joined a tree they are
	// its own, lower, limits and count what the call and the calls it started spent.
	tokens   int64
	usd      float64
	nested   bool         // the call joined a tree that has limits of its own
	limits   ledgerLimits // written once, by the call that creates the ledger
	keepDays int
}

// meter counts what one call spends, turn by turn, and keeps the ledger of its run tree. It
// is wired into ToolNexus through three hooks: BeforeLLM (is there room for another turn),
// the metric event (what the provider reported) and AfterLLM (record the turn; stop the run
// when a limit is passed). A call stopped part way keeps what it already spent.
//
// Counts follow spec section 16.7: In counts the cached part on both wires, so ToolNexus's
// Anthropic prompt count gets the cache tokens added back. A turn the provider reports nothing
// for is estimated from the bytes sent and received and marked estimated.
type meter struct {
	mu  sync.Mutex
	cfg meterConfig
	led *ledger // opened with the first turn, so a call that never reaches a model leaves no file

	// the attempt in force
	anthropic bool
	system    string // the Anthropic wire carries the system prompt outside the messages
	rates     Rates
	source    string

	// what the call has spent, over every attempt of its fallback chain
	turns     int
	in        int64
	out       int64
	cached    int64
	estimated bool
	usd       float64
	usdSource string

	// the turn in flight
	sent         int64      // bytes the turn sends: system prompt, messages and tool definitions
	metric       turnMetric // what the provider reported for it
	streamed     int64      // bytes of reply text streamed since the last tool event: the last turn's text
	stopStreamed bool       // a limit stopped a streamed, unmetered turn; runEnded charges what it streamed

	// An unmetered turn is charged for what it sent when it ends. What it received is charged
	// when the transcript shows it: at the next turn, or, for the last turn, when the run ends.
	pending   bool
	accounted int64 // assistant bytes of the transcript already charged, history included

	stopped string // why a limit stopped the call, empty while none has
	failed  error  // why the ledger could not be used
}

type turnMetric struct {
	seen            bool
	in, out, cached int64
}

func newMeter(c meterConfig) *meter {
	return &meter{cfg: c, source: SourceNone}
}

// setAttempt tells the meter which wire, system prompt and rates the next attempt has; a
// fallback chain may cross wires while the count carries on.
func (m *meter) setAttempt(style, system string, rates Rates, source string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.anthropic = style == "anthropic"
	m.system = system
	m.rates, m.source = rates, source
}

// begin opens the ledger and, for the top run, writes the limits of the tree in its first line.
func (m *meter) begin() error {
	if m.led != nil {
		return nil
	}
	if m.cfg.home == "" {
		return errors.New("no askx home")
	}
	led := openLedger(m.cfg.home, m.cfg.runID)
	pruneLedgers(m.cfg.home, m.cfg.keepDays)
	if err := led.start(m.cfg.limits); err != nil {
		return err
	}
	m.led = led
	return nil
}

func (m *meter) fail(err error) error {
	if m.failed == nil {
		m.failed = err
	}
	return errLedger
}

// beforeLLM is the BeforeLLM hook: the room left in the tree is checked before a turn starts,
// so a sibling or a child that spent the budget stops this call too.
func (m *meter) beforeLLM(ev tn.BeforeLLMEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ev.Turn == 0 { // a new ToolNexus run: whatever the transcript already holds is not this run's
		m.accounted = assistantBytes(ev.Messages)
		m.pending = false
	}
	if err := m.begin(); err != nil {
		return m.fail(err)
	}
	var st ledgerState
	var err error
	if m.pending { // what the previous, unmetered turn received is now in the transcript
		m.pending = false
		now := assistantBytes(ev.Messages)
		delta := max(now-m.accounted, 0)
		m.accounted = now
		if delta > 0 {
			st, err = m.spend(0, ceilDiv(delta, 4), 0, true, 0)
		} else {
			st, err = m.led.state()
		}
	} else {
		st, err = m.led.state()
	}
	if err != nil {
		return m.fail(err)
	}
	if why := m.over(st, true); why != "" {
		m.stopped = why
		return errBudgetExceeded
	}
	m.sent = jsonSize(ev.Messages)
	if len(ev.Tools) > 0 {
		m.sent += jsonSize(ev.Tools)
	}
	if m.anthropic {
		m.sent += int64(len(m.system))
	}
	return nil
}

// room says whether the tree has room for something more to be spent. before is true where the
// something has not started (a total at the limit is then enough to stop), false where it has.
func (m *meter) room(before bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.begin(); err != nil {
		return m.fail(err)
	}
	st, err := m.led.state()
	if err != nil {
		return m.fail(err)
	}
	if why := m.over(st, before); why != "" {
		m.stopped = why
		return errBudgetExceeded
	}
	return nil
}

// decisionCharge is what one call to a classifier cost: a check of the risk guard, or one
// evaluation of a decide call.
type decisionCharge struct {
	in, out  int64
	reported bool    // the classifier said what it used
	usd      float64 // the cost it reported, 0 when it did not
	sent     int64   // what was sent, in bytes: the estimate when nothing was reported
	turn     bool    // counts as a turn of the call; a check of the guard does not
}

// chargeDecision adds one call to a classifier to the call's count and to the ledger. rates price
// it as the decision profile is priced, after the cost the classifier reported, which is used as
// it is; a call the backend reported no tokens for is counted from what was sent and marked
// estimated.
func (m *meter) chargeDecision(c decisionCharge, rates Rates, source string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.begin(); err != nil {
		return m.fail(err)
	}
	in, out := c.in, c.out
	estimated := !c.reported
	if estimated {
		in, out = ceilDiv(c.sent, 4), 0
	}
	m.in += in
	m.out += out
	m.estimated = m.estimated || estimated
	if c.turn {
		m.turns++
	}
	var usd float64
	switch {
	case c.usd > 0:
		usd = c.usd
		m.usdSource = SourceReported
	case source != SourceNone:
		usd = rates.tokenUSD(in, out, 0)
		m.usdSource = source
	}
	m.usd += usd
	st, err := m.led.add(ledgerEntry{Call: m.cfg.call, Parent: m.cfg.parent, Tokens: in + out, USD: usd, Estimated: estimated})
	if err != nil {
		return m.fail(err)
	}
	if why := m.over(st, false); why != "" {
		m.stopped = why
		return errBudgetExceeded
	}
	return nil
}

// mediaCharge is what one generation cost: an image, or a video.
type mediaCharge struct {
	in, out int64   // the tokens the provider reported, 0 when it reported none
	usd     float64 // the cost the provider reported, 0 when it did not
	cost    int64   // the profile's cost in tokens for one unit
	units   float64 // images, or seconds of video
}

// chargeMedia adds one generation to the call's count and to the ledger (spec sections 16.6 and
// 16.7). Tokens are the ones the provider reported, else the profile's cost times the units, else
// none, and then the returned warning says so, because a generation is never counted as free
// without it being said. The cost in USD is the one the provider reported, used as it is, else
// the unit price (rates, from source) times the units.
func (m *meter) chargeMedia(c mediaCharge, rates Rates, source string) (warning string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.begin(); err != nil {
		return "", m.fail(err)
	}
	in, out := c.in, c.out
	estimated := false
	if c.in+c.out == 0 {
		var tokens int64
		tokens, warning = mediaTokens(0, c.cost, c.units)
		in, out = 0, tokens
		estimated = tokens > 0 // a number the profile gave, not one the provider counted
	}
	m.in += in
	m.out += out
	m.estimated = m.estimated || estimated
	m.turns++
	var usd float64
	switch {
	case c.usd > 0:
		usd = c.usd
		m.usdSource = SourceReported
	case rates.Unit > 0 && source != SourceNone:
		usd = rates.unitUSD(c.units)
		m.usdSource = source
	}
	m.usd += usd
	st, lerr := m.led.add(ledgerEntry{Call: m.cfg.call, Parent: m.cfg.parent, Tokens: in + out, USD: usd, Estimated: estimated})
	if lerr != nil {
		return warning, m.fail(lerr)
	}
	if why := m.over(st, false); why != "" {
		m.stopped = why
		return warning, errBudgetExceeded
	}
	return warning, nil
}

// adopt counts what a call made for this one spent as this call's own: its turns, tokens and cost.
// The ledger is not written again, because that call wrote it as it ran.
func (m *meter) adopt(res *Result) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.turns += res.Turns
	m.in += res.Usage.In
	m.out += res.Usage.Out
	m.cached += res.Usage.Cached
	m.estimated = m.estimated || res.Usage.Estimated
	if res.USDSource != "" && res.USDSource != SourceNone {
		m.usd += res.USD
		m.usdSource = res.USDSource
	}
}

// onMetric is the ToolNexus metric callback: it keeps what the provider reported for the turn
// that just ended. The hook that follows records it.
func (m *meter) onMetric(ev tn.MetricEvent) {
	if ev.Event != "llm" || ev.Status != "ok" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.turns++
	in := int64(ev.PromptTokens)
	if m.anthropic {
		in += int64(ev.CacheReadTokens + ev.CacheWriteTokens)
	}
	m.metric = turnMetric{seen: true, in: in, out: int64(ev.CompletionTokens), cached: int64(ev.CacheReadTokens)}
}

// afterLLM is the AfterLLM hook: it records the turn and stops the run once a limit is passed,
// before the tools of the turn run.
func (m *meter) afterLLM(ev tn.AfterLLMEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.metric
	m.metric = turnMetric{}
	if !t.seen {
		return nil
	}
	if err := m.begin(); err != nil {
		return m.fail(err)
	}
	estimated := t.in+t.out == 0
	in, out, cached := t.in, t.out, t.cached
	if estimated { // the provider reported nothing: count what was sent, and what came back later
		in, cached = ceilDiv(m.sent, 4), 0
		m.pending = true
	}
	st, err := m.spend(in, out, cached, estimated, reportedCost(ev.Response))
	if err != nil {
		return m.fail(err)
	}
	if why := m.over(st, false); why != "" {
		if estimated { // the run stops here, so no later turn shows this reply: count it now
			b := replyBytes(ev.Response)
			if b == 0 { // a streamed response does not carry its text; the stream may still be
				// delivering it, so runEnded counts what was streamed once the run is over
				m.stopStreamed = true
			} else {
				m.pending = false
			}
			if n := ceilDiv(b, 4); n > 0 {
				st2, err := m.spend(0, n, 0, true, 0)
				if err != nil {
					return m.fail(err)
				}
				why = m.over(st2, false) // the reason names what was really spent
			}
		}
		m.stopped = why
		return errBudgetExceeded
	}
	return nil
}

// runEnded settles an unmetered last turn. Its reply is the final text of the run, which no
// later turn shows.
func (m *meter) runEnded(final string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.pending {
		return
	}
	m.pending = false
	out := ceilDiv(int64(len(final)), 4)
	if out == 0 && m.stopStreamed {
		out = ceilDiv(m.streamed, 4)
	}
	if out == 0 {
		return
	}
	if err := m.begin(); err != nil {
		m.fail(err)
		return
	}
	st, err := m.spend(0, out, 0, true, 0)
	if err != nil {
		m.fail(err)
		return
	}
	if why := m.over(st, false); why != "" && (m.stopped == "" || m.stopStreamed) {
		m.stopped = why // a stopped streamed turn: the reason names what was really spent
	}
}

// spend adds one turn to the call's own count and to the ledger and returns the ledger's total
// with it. reported is the cost the provider gave for the turn, 0 when it gave none.
func (m *meter) spend(in, out, cached int64, estimated bool, reported float64) (ledgerState, error) {
	m.in += in
	m.out += out
	m.cached += cached
	m.estimated = m.estimated || estimated
	usd, src := m.priceOf(in, out, cached, reported)
	m.usd += usd
	if src != SourceNone {
		m.usdSource = src
	}
	return m.led.add(ledgerEntry{Call: m.cfg.call, Parent: m.cfg.parent, Tokens: in + out, USD: usd, Estimated: estimated})
}

// priceOf prices a turn in the order of spec section 8: the cost the provider reported, then
// the rates of the attempt. A turn nothing prices costs 0 and is marked none, never free.
func (m *meter) priceOf(in, out, cached int64, reported float64) (float64, string) {
	if reported > 0 {
		return reported, SourceReported
	}
	if m.source == SourceNone {
		return 0, SourceNone
	}
	return m.rates.tokenUSD(in, out, cached), m.source
}

// over says why a ledger total stops the call, or "" when it does not. A turn about to start
// needs room, so a total that has reached the limit is enough; a turn that has run is stopped
// only when it passed the limit. The limits of the tree hold the total of every call in it. A
// call that joined a tree may have limits of its own as well, and those hold what it and the
// calls it started spent.
func (m *meter) over(st ledgerState, before bool) string {
	hit := func(spent, limit float64) bool { return limit > 0 && (spent > limit || before && spent >= limit) }
	var tok int64
	var usd float64
	if st.Limits.Tokens != nil {
		tok = *st.Limits.Tokens
	}
	if st.Limits.USD != nil {
		usd = *st.Limits.USD
	}
	own := m.in + m.out
	if hit(float64(st.Tokens), float64(tok)) {
		if own == st.Tokens {
			return fmt.Sprintf("token budget %s used up: %d tokens spent over %d turn(s)", formatSize(tok), st.Tokens, m.turns)
		}
		return fmt.Sprintf("token budget %s used up: %d tokens spent in the run (%d by this call)", formatSize(tok), st.Tokens, own)
	}
	if hit(st.USD, usd) {
		return fmt.Sprintf("USD budget $%s used up: $%.4f spent", strconv.FormatFloat(usd, 'f', -1, 64), st.USD)
	}
	if m.cfg.nested {
		subTok, subUSD := st.under(m.cfg.call)
		if hit(float64(subTok), float64(m.cfg.tokens)) {
			return fmt.Sprintf("token budget %s used up: %d tokens spent by this call and the calls it started", formatSize(m.cfg.tokens), subTok)
		}
		if hit(subUSD, m.cfg.usd) {
			return fmt.Sprintf("USD budget $%s used up: $%.4f spent by this call and the calls it started", strconv.FormatFloat(m.cfg.usd, 'f', -1, 64), subUSD)
		}
	}
	return ""
}

func (m *meter) stoppedReason() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stopped
}

// failure is the ledger problem that stopped the call, nil while there has been none.
func (m *meter) failure() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.failed
}

// cost is the call's USD and where its price came from.
func (m *meter) cost() (float64, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.usdSource == "" {
		return 0, SourceNone
	}
	return roundUSD(m.usd), m.usdSource
}

// snapshot returns the turns and usage counted so far.
func (m *meter) snapshot() (int, Usage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.turns, Usage{In: m.in, Out: m.out, Cached: m.cached, Total: m.in + m.out, Estimated: m.estimated}
}

// settle returns the turns and usage of a finished run. The metric events are what was spent,
// aborted turns included; the run result only fills in when no event arrived.
func (m *meter) settle(res tn.RunResult) (int, Usage) {
	m.runEnded(res.Text)
	turns, u := m.snapshot()
	if turns == 0 {
		turns = res.Turns
	}
	if u.Total == 0 && res.Usage != (tn.Usage{}) {
		in := int64(res.Usage.PromptTokens)
		if m.anthropic {
			in += int64(res.Usage.CacheReadTokens + res.Usage.CacheWriteTokens)
		}
		u = Usage{In: in, Out: int64(res.Usage.CompletionTokens), Cached: int64(res.Usage.CacheReadTokens)}
		u.Total = u.In + u.Out
	}
	return turns, u
}

// reportedCost is the cost a provider gave for a turn in its own reply (OpenRouter-style
// usage.cost on the OpenAI wire), 0 when it gave none. A streamed reply is not shown to the
// hook, so a streamed turn never has one.
func reportedCost(resp map[string]any) float64 {
	usage, _ := resp["usage"].(map[string]any)
	if c, ok := usage["cost"].(float64); ok && c > 0 {
		return c
	}
	return 0
}

func ceilDiv(a, b int64) int64 { return (a + b - 1) / b }

// mediaTokens is what a media generation is charged in tokens (spec section 16.7): the tokens
// the provider reported if it reported any, else the profile's cost times the units (1 per
// image, the seconds of a video), else nothing, with a warning for the audit record.
func mediaTokens(reported, cost int64, units float64) (tokens int64, warning string) {
	switch {
	case reported > 0:
		return reported, ""
	case cost > 0 && units > 0:
		return int64(math.Ceil(float64(cost) * units)), ""
	}
	return 0, "the provider reported no cost for this generation and the profile has no cost: charged 0 tokens"
}

// countWriter counts the bytes written to it.
type countWriter struct{ n int64 }

func (c *countWriter) Write(p []byte) (int, error) { c.n += int64(len(p)); return len(p), nil }

// jsonSize is the length in bytes of v as JSON, with no HTML escaping.
func jsonSize(v any) int64 {
	var c countWriter
	enc := json.NewEncoder(&c)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil || c.n == 0 {
		return 0
	}
	return c.n - 1 // Encode ends the value with a newline
}

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

// assistantBytes is what the model has said in a transcript, in bytes: the text of its
// messages and the names and arguments of the tools it called, on either wire.
// sawText notes reply text a stream delivered, and sawTool a tool event, which ends a turn's text.
// What streamed after the last tool event is the last turn's text: a turn that a limit stops is
// charged for it at runEnded, because its response does not carry the streamed text.
func (m *meter) sawText(n int) {
	m.mu.Lock()
	m.streamed += int64(n)
	m.mu.Unlock()
}

func (m *meter) sawTool() {
	m.mu.Lock()
	m.streamed = 0
	m.mu.Unlock()
}

// replyBytes is the size of the assistant message in a provider response, OpenAI's (choices) or
// Anthropic's (content blocks), counted as assistantBytes counts a transcript.
func replyBytes(resp map[string]any) int64 {
	if ch, ok := resp["choices"].([]any); ok && len(ch) > 0 {
		msg := asMap(asMap(ch[0])["message"])
		return assistantBytes([]any{map[string]any{"role": "assistant", "content": msg["content"], "tool_calls": msg["tool_calls"]}})
	}
	return assistantBytes([]any{map[string]any{"role": "assistant", "content": resp["content"]}})
}

func assistantBytes(msgs []any) int64 {
	var n int64
	for _, raw := range msgs {
		m := asMap(raw)
		if asString(m["role"]) != "assistant" {
			continue
		}
		switch c := m["content"].(type) {
		case string:
			n += int64(len(c))
		case []any: // Anthropic: content blocks
			for _, b := range c {
				blk := asMap(b)
				switch asString(blk["type"]) {
				case "text":
					n += int64(len(asString(blk["text"])))
				case "thinking":
					n += int64(len(asString(blk["thinking"])))
				case "tool_use":
					n += int64(len(asString(blk["name"]))) + jsonSize(blk["input"])
				}
			}
		}
		if calls, ok := m["tool_calls"].([]any); ok { // OpenAI
			for _, c := range calls {
				fn := asMap(asMap(c)["function"])
				n += int64(len(asString(fn["name"]))) + int64(len(asString(fn["arguments"])))
			}
		}
	}
	return n
}
