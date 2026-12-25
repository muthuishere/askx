package askx

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	tn "github.com/muthuishere/toolnexus/golang"
)

// The decide call (spec section 3). A decision asks a ToolNexus classifier one of four things,
// each a typed question of the classifier:
//
//	yes or no   one noul question: the probability that the statement is true
//	--pick      one choice question over the options
//	--rank      one score question per item; the items are then sorted
//	--filter    one noul question per item
//
// The probabilities are banded with ToolNexus's Thresholds, whose ends are inclusive (0.8 and 0.2
// unless decide.yes and decide.no say otherwise). askx never uses Ask, Gate or Policy for this:
// their bands are exclusive and different.

// What a decide call asks for.
const (
	modeAnswer = ""       // a yes or no
	modePick   = "pick"   // one of the options
	modeRank   = "rank"   // the items in order
	modeFilter = "filter" // the items that pass
)

// The three words of a yes-or-no answer.
const (
	decideYes    = "yes"
	decideNo     = "no"
	decideUnsure = "unsure"
)

// maxDecideItems bounds the items of one call. Each item is a call to the classifier, so the bound
// is the number of calls a single command can make (spec section 14).
const maxDecideItems = 1000

// The names of the question each mode asks. They address the answers in a Decision and are never
// sent.
const (
	qAnswer = "answer"
	qPick   = "pick"
	qRank   = "fit"
	qFilter = "keep"
)

// The role of the classifier in each mode, which ToolNexus puts next to the state of the question.
// The body of a decision agent replaces it.
const (
	roleAnswer = "You decide whether a statement is true, judging it only from the input you are given."
	rolePick   = "You pick the one option that best answers a question, judging the options only from what is said of each."
	roleRank   = "You rate how well one item fits what a question asks for, judging it only from what is said of it, so that items can be put in order."
	roleFilter = "You decide whether one item meets a condition, judging it only from what is said of it, so that items that do not can be dropped."
)

// rankLevels is the rubric of a ranking: the same five levels for any question, lowest first.
var rankLevels = []string{
	"does not fit what the question asks for at all",
	"fits it a little",
	"fits it somewhat",
	"fits it well",
	"fits it completely",
}

// callError is a failure that has an exit code of its own.
type callError struct {
	code int
	msg  string
}

func (e *callError) Error() string { return e.msg }

func usageErr(format string, a ...any) error {
	return &callError{ExitUsage, fmt.Sprintf(format, a...)}
}

func ioErr(format string, a ...any) error { return &callError{ExitIO, fmt.Sprintf(format, a...)} }

// errCode is the exit code of an error and its text: the code it carries, else def.
func errCode(err error, def int) (int, string) {
	var ce *callError
	if errors.As(err, &ce) {
		return ce.code, ce.msg
	}
	return def, err.Error()
}

// decideText is a piece of what a question is about: a file or what is piped in.
type decideText struct {
	Name  string
	Text  string
	Media *decideMedia // in place of Text: an image, audio, video or PDF
}

// decideItem is one option or one item. A name that is a file in the working directory stands for
// what is in the file.
type decideItem struct {
	name  string       // what the answer calls it
	text  string       // the text of the file it names; empty for a plain item
	media *decideMedia // the image, audio, video or PDF it names
}

// value is what the classifier is told of an item in its state.
func (it decideItem) value() any {
	if it.media != nil {
		return map[string]any{"name": it.name, it.media.key: it.media}
	}
	if it.text == "" {
		return it.name
	}
	return map[string]any{"name": it.name, "text": it.text}
}

// meaning is what choosing the item stands for, which is all that tells options apart to the
// classifier.
func (it decideItem) meaning() string {
	if it.media != nil {
		return fmt.Sprintf("Pick %q: the file of that name in options is the answer.", it.name)
	}
	if it.text == "" {
		return fmt.Sprintf("Pick %q: it is the answer.", it.name)
	}
	return fmt.Sprintf("Pick %q: the file whose text is the answer.\n%s", it.name, it.text)
}

// decideCall is what a decide call asks, read from its flags and its input.
type decideCall struct {
	mode     string
	question string
	evidence []decideText // the -f files and the text piped in: what the question is about
	items    []decideItem // pick and rank: the items given; filter: the lines
	role     string
}

// decideMode reads which of --pick, --rank and --filter a call has: at most one.
func (o *callOpts) decideMode() (string, error) {
	var set []string
	if len(o.pick) > 0 {
		set = append(set, "--pick")
	}
	if len(o.rank) > 0 {
		set = append(set, "--rank")
	}
	if o.filter {
		set = append(set, "--filter")
	}
	switch len(set) {
	case 0:
		return modeAnswer, nil
	case 1:
		return strings.TrimPrefix(set[0], "--"), nil
	}
	return "", usageErr("%s cannot be combined: a decision is a yes or no, a pick, a ranking or a filter", strings.Join(set, " and "))
}

// checkItems checks the options of --pick or the items of --rank.
func checkItems(flag string, items []string, most int) ([]string, error) {
	if len(items) < 2 {
		return nil, usageErr("%s needs at least 2 items, comma separated", flag)
	}
	if len(items) > most {
		return nil, usageErr("%s takes at most %d items, got %d", flag, most, len(items))
	}
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	for _, it := range items {
		it = strings.TrimSpace(it)
		switch {
		case it == "":
			return nil, usageErr("%s has an empty item", flag)
		case seen[it]:
			return nil, usageErr("%s names %q twice", flag, it)
		}
		seen[it] = true
		out = append(out, it)
	}
	return out, nil
}

// isText says whether bytes are text a decision can read.
func isText(b []byte) bool { return utf8.Valid(b) && !bytes.Contains(b, []byte{0}) }

// readTextFile reads a file the way -f does, and refuses what is not text. who is what reads it:
// an image call.
func readTextFile(p, who string) (string, error) {
	if _, ok := isMultimodalFile(p); ok {
		return "", usageErr("%s is an image or a PDF: %s reads text", p, who)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "", ioErr("read input %s: %v", p, err)
	}
	if !isText(data) {
		return "", usageErr("%s is not text: %s reads text", p, who)
	}
	return string(data), nil
}

// describeItem reads an item: a name that is a regular file stands for what is in it.
func describeItem(name string) (decideItem, error) {
	st, err := os.Stat(name)
	if err != nil || !st.Mode().IsRegular() {
		return decideItem{name: name}, nil
	}
	text, media, err := readDecideFile(name)
	if err != nil {
		return decideItem{}, err
	}
	return decideItem{name: name, text: strings.TrimSpace(text), media: media}, nil
}

// lines are the non-empty lines of text, trimmed.
func lines(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// readDecision reads what a decide call asks and what it is about. The prompt is the question; the
// -f files and the text piped in are what it is about, except for --filter, where they are the
// items: a line of text each, or a file each when it is an image, audio, video or PDF. With no
// prompt, text piped in is the question.
func (r *run) readDecision() (*decideCall, promptInput, error) {
	o := r.o
	mode, err := o.decideMode()
	if err != nil {
		return nil, promptInput{}, err
	}
	c := &decideCall{mode: mode, role: roleAnswer}
	switch mode {
	case modePick:
		c.role = rolePick
	case modeRank:
		c.role = roleRank
	case modeFilter:
		c.role = roleFilter
	}
	if r.agent != nil && strings.TrimSpace(r.agent.Body) != "" {
		c.role = strings.TrimSpace(r.agent.Body)
	}

	prompt := strings.TrimSpace(o.prompt)
	stdinUsed := false
	readStdin := func() (string, *decideMedia, error) {
		stdinUsed = true
		if o.stdin == nil {
			return "", nil, ioErr("-f -: no stdin available")
		}
		data, err := io.ReadAll(io.LimitReader(o.stdin, maxDecideInline+1))
		if err != nil {
			return "", nil, ioErr("read stdin: %v", err)
		}
		if len(data) > maxDecideInline {
			return "", nil, usageErr("stdin is over %d MB", maxDecideInline>>20)
		}
		if len(data) == 0 {
			return "", nil, nil
		}
		if strings.HasPrefix(strings.TrimSpace(string(data[:min(len(data), 8)])), "data:") {
			part, err := decodeInlineMedia(data, "stdin")
			if err != nil {
				return "", nil, usageErr("%v", err)
			}
			if data, err = base64.StdEncoding.DecodeString(part.Data); err != nil {
				return "", nil, usageErr("stdin: %v", err)
			}
		}
		m, err := decideMediaFrom("stdin", data)
		if err != nil || m != nil {
			return "", m, err
		}
		return strings.TrimSpace(string(data)), nil, nil
	}
	var listed []decideItem // --filter: the items
	takeMedia := func(m *decideMedia) {
		if mode == modeFilter {
			listed = append(listed, decideItem{name: m.Name, media: m})
		} else {
			c.evidence = append(c.evidence, decideText{Name: m.Name, Media: m})
		}
	}
	take := func(name, text string) {
		if mode == modeFilter {
			for _, l := range lines(text) {
				listed = append(listed, decideItem{name: l})
			}
		} else {
			c.evidence = append(c.evidence, decideText{Name: name, Text: text})
		}
	}

	files := make([]string, 0, len(o.files)+len(o.attach)+len(o.media))
	for _, f := range o.files {
		files = append(files, r.expand(f))
	}
	for _, a := range o.attach {
		files = append(files, attachRef(r.expand(a)))
	}
	for i := range o.media {
		files = append(files, fmt.Sprintf("%s%d", memPrefix, i))
	}
	for _, p := range files {
		switch {
		case p == "-":
			if stdinUsed {
				return nil, promptInput{}, usageErr("-f - can be given once")
			}
			text, m, err := readStdin()
			switch {
			case err != nil:
				return nil, promptInput{}, err
			case m != nil:
				takeMedia(m)
			case text == "":
				return nil, promptInput{}, ioErr("read stdin: empty")
			default:
				take("stdin", text)
			}
		case strings.HasPrefix(p, attachPrefix) || strings.HasPrefix(p, memPrefix):
			m, err := r.readAttached(p)
			if err != nil {
				return nil, promptInput{}, err
			}
			takeMedia(m)
		default:
			m, isURL, err := decideURL(p)
			text := ""
			if isURL && err == nil && o.request {
				err = usageErr("files: %s is not a path inside the server's working directory", m.Name)
			}
			if !isURL {
				text, m, err = readDecideFile(p)
			}
			switch {
			case err != nil:
				return nil, promptInput{}, err
			case m != nil:
				takeMedia(m)
			default:
				take(p, text)
			}
		}
	}
	if o.stdinPiped && o.stdin != nil && !stdinUsed {
		text, m, err := readStdin()
		if err != nil {
			return nil, promptInput{}, err
		}
		switch {
		case m != nil:
			takeMedia(m)
		case text == "":
		case mode == modeFilter:
			take("stdin", text)
		case prompt == "":
			prompt = text // the question comes on stdin
		default:
			take("stdin", text)
		}
	}
	if prompt == "" {
		if mode == modeFilter {
			return nil, promptInput{}, usageErr("--filter needs a prompt: the condition each item is checked against")
		}
		return nil, promptInput{}, usageErr("no input: give a question, as a prompt or on stdin")
	}
	c.question = prompt

	switch mode {
	case modePick, modeRank:
		given, flag, most := o.pick, "--pick", tn.MaxChoiceOptions
		if mode == modeRank {
			given, flag, most = o.rank, "--rank", maxDecideItems
		}
		names, err := checkItems(flag, given, most)
		if err != nil {
			return nil, promptInput{}, err
		}
		for _, n := range names {
			it, err := describeItem(n)
			if err != nil {
				return nil, promptInput{}, err
			}
			c.items = append(c.items, it)
		}
	case modeFilter:
		if len(listed) == 0 {
			return nil, promptInput{}, usageErr("--filter has no items: give them as lines, in -f files or on stdin, or give images, audio, videos or PDFs with -f")
		}
		if len(listed) > maxDecideItems {
			return nil, promptInput{}, usageErr("--filter takes at most %d items, got %d: split the input", maxDecideItems, len(listed))
		}
		c.items = listed
	}
	for i, m := range c.files() {
		m.key = fmt.Sprintf("askx-file-%04d", i+1)
	}

	// what the audit record shows of the input when audit.content is on
	var b strings.Builder
	b.WriteString(c.question)
	for _, e := range c.evidence {
		if e.Media != nil {
			fmt.Fprintf(&b, "\n\n[attachment: %s (%s, %d bytes)]", e.Name, e.Media.MIME, len(e.Media.Data))
			continue
		}
		fmt.Fprintf(&b, "\n\n<file path=%q>\n%s\n</file>", e.Name, e.Text)
	}
	if len(c.items) > 0 {
		b.WriteString("\n\n<items>")
		for _, it := range c.items {
			b.WriteString("\n" + it.name)
		}
		b.WriteString("\n</items>")
	}
	return c, promptInput{text: b.String()}, nil
}

// questions are the questions the call asks of the classifier.
func (c *decideCall) questions() map[string]tn.Question {
	switch c.mode {
	case modePick:
		crit := make(map[string]string, len(c.items))
		for _, it := range c.items {
			crit[it.name] = it.meaning()
		}
		return map[string]tn.Question{qPick: tn.ChoiceQuestion{Instructions: c.question, Criteria: crit}}
	case modeRank:
		return map[string]tn.Question{qRank: tn.ScoreQuestion{Instructions: c.question, Criteria: rankLevels}}
	case modeFilter:
		return map[string]tn.Question{qFilter: tn.NoulQuestion{Instructions: c.question}}
	}
	return map[string]tn.Question{qAnswer: tn.NoulQuestion{Instructions: c.question}}
}

// states are the states to ask the questions about: one, or one per item for a ranking and a
// filter. The input is the same list in each.
func (c *decideCall) states() []map[string]any {
	var input []any
	for _, e := range c.evidence {
		if e.Media != nil {
			input = append(input, map[string]any{"name": e.Name, e.Media.key: e.Media})
			continue
		}
		input = append(input, map[string]any{"name": e.Name, "text": e.Text})
	}
	one := func(item any) map[string]any {
		s := map[string]any{"role": c.role}
		if input != nil {
			s["input"] = input
		}
		if item != nil {
			s["item"] = item
		}
		return s
	}
	if c.mode != modeRank && c.mode != modeFilter {
		s := one(nil)
		var options []any // the text of an option is in its criterion; a file can only be in the state
		for _, it := range c.items {
			if it.media != nil {
				options = append(options, it.value())
			}
		}
		if options != nil {
			s["options"] = options
		}
		return []map[string]any{s}
	}
	out := make([]map[string]any, len(c.items))
	for i, it := range c.items {
		out[i] = one(it.value())
	}
	return out
}

// questionsSize is how many bytes the questions add to every request.
func questionsSize(qs map[string]tn.Question) int64 {
	wire := make(map[string]any, len(qs))
	for k, q := range qs {
		wire[k] = tn.QuestionWire(q)
	}
	return jsonSize(wire)
}

// evaluate asks the classifier the questions about every state, at most as many at a time as
// ToolNexus's own batch runs, and counts each answer in the budget as it arrives. The first
// failure, or a budget that is spent, stops the rest from starting; an answer already on its way is
// still counted, so a call can pass its limit by what is in flight.
func (r *run) evaluate(ctx context.Context, cl *tn.Classifier, ds *decisionSource, c *decideCall) ([]tn.Decision, error) {
	qs, states := c.questions(), c.states()
	qsize := questionsSize(qs)
	n := len(states)
	out := make([]tn.Decision, n)
	errs := make([]error, n)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	sem := make(chan struct{}, min(n, tn.DefaultClassifierBatchConcurrency))
	var wg sync.WaitGroup
launch:
	for i := range states {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break launch
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			d, err := r.evaluateOne(ctx, cl, ds, states[i], qs, qsize)
			if err != nil {
				errs[i] = err
				cancel()
				return
			}
			out[i] = d
		}(i)
	}
	wg.Wait()

	for i, err := range errs { // the first failure that is not the effect of another
		if err == nil || errors.Is(err, context.Canceled) {
			continue
		}
		if n > 1 && !errors.Is(err, errBudgetExceeded) && !errors.Is(err, errLedger) {
			err = fmt.Errorf("item %d: %w", i+1, err)
		}
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// evaluateOne is one question set about one state: room in the budget first, the answer checked
// and counted after.
func (r *run) evaluateOne(ctx context.Context, cl *tn.Classifier, ds *decisionSource, state map[string]any, qs map[string]tn.Question, qsize int64) (tn.Decision, error) {
	if err := r.meter.room(true); err != nil {
		return tn.Decision{}, err
	}
	d, err := cl.Evaluate(ctx, ds.withImages(state), qs)
	if err != nil {
		return tn.Decision{}, err
	}
	if ds.reportsTokens {
		c := decisionCharge{
			in: int64(d.Usage.InputTokens), out: int64(d.Usage.OutputTokens),
			sent: jsonSize(state) + qsize, turn: true,
		}
		c.reported = c.in+c.out > 0
		if d.Usage.Cost != nil && *d.Usage.Cost > 0 {
			c.usd = *d.Usage.Cost
		}
		if err := r.meter.chargeDecision(c, ds.rates, ds.source); err != nil {
			return tn.Decision{}, err
		}
	} else if err := r.meter.room(false); err != nil { // the call that answered was counted by itself: is there room still?
		return tn.Decision{}, err
	}
	if err := tn.ValidateDecision(qs, d); err != nil { // fail closed: the answer must be exactly the questions asked
		return tn.Decision{}, err
	}
	return d, nil
}

// decideThresholds are the bands of a call: decide.yes and decide.no of the config, and ToolNexus's
// own minimum confidence for a pick or a score.
func (c *Config) decideThresholds() tn.Thresholds {
	return tn.Thresholds{Yes: c.yesBand(), No: c.noBand(), MinConfidence: tn.DefaultThresholds.MinConfidence}
}

// bandWord is the word of a yes-or-no band.
func bandWord(band string) (word string, code int) {
	switch band {
	case tn.BandYes:
		return decideYes, ExitOK
	case tn.BandNo:
		return decideNo, ExitNo
	}
	return decideUnsure, ExitUnsure
}

// outcome turns the decisions of the classifier into the answer, the data and the exit code of the
// call (spec section 16.8).
func (c *decideCall) outcome(th tn.Thresholds, ds []tn.Decision) (answer string, data map[string]any, code int) {
	calibrated := true
	for _, d := range ds {
		calibrated = calibrated && d.Calibrated
	}
	switch c.mode {
	case modePick:
		a, _ := ds[0].Answers[qPick].(tn.ChoiceAnswer)
		sure := th.Band(a) == tn.BandYes && !a.NearUniform
		p, ok := a.Probabilities[a.Choice]
		if !ok {
			p = a.Confidence
		}
		probs := make(map[string]any, len(a.Probabilities))
		for k, v := range a.Probabilities {
			probs[k] = v
		}
		data = map[string]any{"pick": a.Choice, "probability": p, "probabilities": probs, "confidence": a.Confidence, "sure": sure, "calibrated": calibrated}
		if sure {
			return a.Choice, data, ExitOK
		}
		return decideUnsure, data, ExitUnsure

	case modeRank:
		type scored struct {
			item  string
			score float64
		}
		rs := make([]scored, len(ds))
		for i, d := range ds {
			a, _ := d.Answers[qRank].(tn.ScoreAnswer)
			rs[i] = scored{c.items[i].name, a.Score}
		}
		sort.SliceStable(rs, func(i, j int) bool { return rs[i].score > rs[j].score })
		names := make([]string, len(rs))
		ranking := make([]any, len(rs))
		for i, s := range rs {
			names[i] = s.item
			ranking[i] = map[string]any{"item": s.item, "score": s.score}
		}
		return strings.Join(names, "\n"), map[string]any{"ranking": ranking, "calibrated": calibrated}, ExitOK

	case modeFilter:
		kept := []string{}
		items := make([]any, len(ds))
		for i, d := range ds {
			a, _ := d.Answers[qFilter].(tn.NoulAnswer)
			word, _ := bandWord(th.Band(a))
			items[i] = map[string]any{"item": c.items[i].name, "probability": a.Noul, "answer": word}
			if word == decideYes {
				kept = append(kept, c.items[i].name)
			}
		}
		return strings.Join(kept, "\n"), map[string]any{"kept": kept, "items": items, "calibrated": calibrated}, ExitOK
	}

	a, _ := ds[0].Answers[qAnswer].(tn.NoulAnswer)
	word, code := bandWord(th.Band(a))
	return word, map[string]any{"answer": word, "probability": a.Noul, "calibrated": calibrated}, code
}

// decideAttempt makes the decision with one profile of the chain. A success, a no and an unsure are
// all answers, and the exit code says which; anything else is the reason the profile could not
// decide.
func (r *run) decideAttempt(ctx context.Context, name string, primary bool) (code int, model, msg string) {
	res := r.res
	p := r.cfg.Profiles[name]
	res.Profile = name
	r.provider = p.Provider
	override := r.modelFor(name, primary)
	model = firstNonEmpty(r.expand(override), r.expand(p.Model))
	res.Model = model

	ds, err := r.decisionSource(ctx, name, override, true)
	if err != nil {
		return ExitConfig, model, err.Error()
	}
	if err := ds.takes(r.dc.files()); err != nil {
		return ExitConfig, model, err.Error()
	}
	cl, err := ds.build(func(ev tn.MetricEvent) {
		if ev.Event == tn.MetricClassifierWarning {
			r.warn("%s", ev.Warning)
		}
	})
	if err != nil {
		return ExitConfig, model, fmt.Sprintf("profile %q: %v", name, err)
	}
	if err := r.meter.room(true); err != nil { // also opens the ledger, which a nested call joins
		if f := r.meter.failure(); f != nil {
			return ExitIO, model, "budget ledger: " + f.Error()
		}
		return ExitIncomplete, model, r.meter.stoppedReason()
	}

	ds2, err := r.evaluate(ctx, cl, ds, r.dc)
	res.Turns, res.Usage = r.meter.snapshot()
	res.USD, res.USDSource = r.meter.cost()
	if f := r.meter.failure(); f != nil {
		return ExitIO, model, "budget ledger: " + f.Error()
	}
	if errors.Is(err, errBudgetExceeded) || r.meter.stoppedReason() != "" {
		return ExitIncomplete, model, r.meter.stoppedReason()
	}
	if err != nil {
		if ec, em := errCode(err, ExitError); ec == ExitIncomplete || ec == ExitConfig || ec == ExitIO {
			return ec, model, firstLine(em, 400)
		}
		return ExitError, model, concise(err)
	}
	if len(ds2) > 0 && ds2[0].Model != "" {
		res.Model = ds2[0].Model
	}

	answer, data, code := r.dc.outcome(r.cfg.decideThresholds(), ds2)
	res.Data = data
	if r.outPath != "" {
		if err := writeFile(r.outPath, answer); err != nil {
			return ExitIO, model, err.Error()
		}
		cwd, _ := os.Getwd()
		r.mu.Lock()
		r.changed[relTo(absWorkdir(r.expand(r.o.workdir), cwd), r.outPath)] = true
		r.mu.Unlock()
		return code, model, ""
	}
	res.Answer = answer
	return code, model, ""
}
