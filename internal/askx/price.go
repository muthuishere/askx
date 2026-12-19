package askx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// askx ships no price table (spec section 8): the user gives prices, askx asks for them,
// caches them and does the arithmetic.

// Where a price came from, as the result and the audit record name it.
const (
	SourceReported = "reported" // the provider said what the call cost
	SourceHook     = "hook"     // the price hook, through its cache
	SourceProfile  = "profile"  // the profile's price
	SourceDefault  = "default"  // the global default_price
	SourceNone     = "none"     // nothing priced the call
)

// Model names what is about to be priced: the object the price hook gets on stdin (spec
// section 16.11) and the argument of a library price function.
type Model struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Does     string `json:"does"`
	Profile  string `json:"profile"`
	URL      string `json:"url"`
}

// key is the cache key of a model: the answer is the same for every profile that uses it.
func (m Model) key() string { return m.Provider + "|" + m.Model + "|" + m.Does }

// Rates are USD rates: In, Out and Cached per 1M tokens, Unit per image or per second. A
// Cached of 0 means the In rate.
type Rates struct {
	In     float64 `json:"in,omitempty"`
	Out    float64 `json:"out,omitempty"`
	Cached float64 `json:"cached,omitempty"`
	Unit   float64 `json:"unit,omitempty"`
}

// priced reports whether the rates are a price. A rate of zero is not one: a profile left at
// its placeholder numbers must not slip under a USD limit as if the call were free.
func (r Rates) priced(does string) bool {
	if does == DoesImage || does == DoesVideo {
		return r.Unit > 0
	}
	return r.In > 0 || r.Out > 0
}

// tokenUSD prices a token count. in counts the cached part, which is charged at the cached rate.
func (r Rates) tokenUSD(in, out, cached int64) float64 {
	c := r.Cached
	if c <= 0 {
		c = r.In
	}
	if cached > in {
		cached = in
	}
	return (float64(in-cached)*r.In + float64(cached)*c + float64(out)*r.Out) / 1e6
}

// unitUSD prices n images, or n seconds of video.
func (r Rates) unitUSD(n float64) float64 { return r.Unit * n }

func ratesOf(p *Price) Rates {
	if p == nil {
		return Rates{}
	}
	v := func(f *float64) float64 {
		if f == nil {
			return 0
		}
		return *f
	}
	return Rates{In: v(p.In), Out: v(p.Out), Cached: v(p.Cached), Unit: v(p.Unit)}
}

// roundUSD drops the float noise of a sum of many small prices.
func roundUSD(x float64) float64 { return math.Round(x*1e10) / 1e10 }

// priceHookTimeout is how long the hook may take; a variable so a test need not wait for it.
var priceHookTimeout = 5 * time.Second

const priceHookMaxOutput = 64 << 10

// priceCache is cache/prices.json: the hook's answers by provider|model|does.
type priceCache map[string]priceEntry

type priceEntry struct {
	Rates     Rates     `json:"rates"`
	FetchedAt time.Time `json:"fetched_at"`
}

func priceCachePath(h string) string { return filepath.Join(h, "cache", "prices.json") }

func loadPriceCache(h string) priceCache {
	c := priceCache{}
	if b, err := os.ReadFile(priceCachePath(h)); err == nil {
		if json.Unmarshal(b, &c) != nil || c == nil { // an unreadable cache is an empty one
			c = priceCache{}
		}
	}
	return c
}

// storePrice writes one answer into the cache. It re-reads the file first so that answers
// another process stored meanwhile are kept; the write is a rename, never a half-written file.
func storePrice(h, key string, e priceEntry) error {
	c := loadPriceCache(h)
	c[key] = e
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(priceCachePath(h)), 0o700); err != nil {
		return err
	}
	return writeAtomic(priceCachePath(h), append(b, '\n'), 0o600)
}

// clearPriceCache is `askx config price --refresh`.
func clearPriceCache(h string) error {
	if err := os.Remove(priceCachePath(h)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// pricer resolves the rates of a model in the order of spec section 8: the price hook through
// its cache, the profile's price, the global default_price. (The cost a provider reports for
// a call comes before all of these and is read from the call itself.)
type pricer struct {
	home string
	cfg  *Config
	env  func(string) string
	fn   func(Model) (Rates, bool) // the library's price function; it stands in for the hook
	now  func() time.Time

	mu    sync.Mutex
	memo  map[Model]priceAnswer
	warns []string
}

type priceAnswer struct {
	rates  Rates
	source string
}

func newPricer(home string, cfg *Config, env func(string) string, fn func(Model) (Rates, bool)) *pricer {
	return &pricer{home: home, cfg: cfg, env: env, fn: fn, now: time.Now, memo: map[Model]priceAnswer{}}
}

// resolve returns the rates for the model and where they came from. A model nothing prices is
// SourceNone, never free. The answer is kept for the rest of the call, so one call asks the
// hook at most once per model.
func (p *pricer) resolve(ctx context.Context, m Model, prof *Profile) (Rates, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if a, ok := p.memo[m]; ok {
		return a.rates, a.source
	}
	var a priceAnswer
	switch r, ok := p.fromHook(ctx, m); {
	case ok && r.priced(m.Does):
		a = priceAnswer{r, SourceHook}
	case prof != nil && ratesOf(prof.Price).priced(m.Does):
		a = priceAnswer{ratesOf(prof.Price), SourceProfile}
	case m.Does != DoesImage && m.Does != DoesVideo && ratesOf(p.cfg.DefaultPrice).priced(m.Does):
		a = priceAnswer{ratesOf(p.cfg.DefaultPrice), SourceDefault}
	default:
		a = priceAnswer{Rates{}, SourceNone}
	}
	p.memo[m] = a
	return a.rates, a.source
}

// warnings are the price problems of the call so far, for its audit record.
func (p *pricer) warnings() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.warns...)
}

func (p *pricer) warn(format string, a ...any) {
	p.warns = append(p.warns, fmt.Sprintf(format, a...))
}

// hookConfigured reports whether anything stands in for step 2.
func (p *pricer) hookConfigured() bool { return p.fn != nil || p.cfg.PriceHook != "" }

// fromHook is step 2: the cached answer while it is fresh, else the hook (or the library's
// function). When the hook fails, the last cached answer stands in, and a failure with nothing
// cached falls through to the next step. Either way the failure is a warning for the audit.
func (p *pricer) fromHook(ctx context.Context, m Model) (Rates, bool) {
	if !p.hookConfigured() {
		return Rates{}, false
	}
	cache := loadPriceCache(p.home)
	ent, have := cache[m.key()]
	if have && p.now().Sub(ent.FetchedAt) < p.cfg.priceTTL() {
		return ent.Rates, true
	}
	var r Rates
	if p.fn != nil {
		var ok bool
		if r, ok = p.fn(m); !ok {
			return Rates{}, false
		}
	} else {
		var err error
		r, err = runPriceHook(ctx, p.hookPath(), m, p.env)
		if err != nil {
			if have {
				p.warn("price hook failed (%v); used the answer cached at %s", err, ent.FetchedAt.UTC().Format(time.RFC3339))
				return ent.Rates, true
			}
			p.warn("price hook failed (%v)", err)
			return Rates{}, false
		}
	}
	if err := storePrice(p.home, m.key(), priceEntry{Rates: r, FetchedAt: p.now().UTC()}); err != nil {
		p.warn("price cache not written: %v", err)
	}
	return r, true
}

func (p *pricer) hookPath() string { return expandHookPath(p.cfg.PriceHook, p.env) }

// expandHookPath turns ~/x into the person's home directory; the path is otherwise used as is.
func expandHookPath(path string, env func(string) string) string {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		return filepath.Join(userHome(env), path[1:])
	}
	return path
}

// hookPathOK reports whether a configured price_hook can be run: an absolute path, or one that
// starts with ~/. A bare name is refused so that the hook is never looked up on PATH.
func hookPathOK(path string) bool {
	return filepath.IsAbs(path) || path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`)
}

// capBuffer keeps what a process writes up to a limit and notes that it wrote more.
type capBuffer struct {
	buf  bytes.Buffer
	over bool
}

func (c *capBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if room := priceHookMaxOutput - c.buf.Len(); len(p) > room {
		c.over = true
		p = p[:max(room, 0)]
	}
	c.buf.Write(p)
	return n, nil
}

// runPriceHook runs the user's hook: the model as one JSON object on stdin, the rates as one
// JSON object on stdout, with a clean environment of PATH and HOME and a short timeout.
func runPriceHook(ctx context.Context, path string, m Model, env func(string) string) (Rates, error) {
	in, _ := json.Marshal(m)
	ctx, cancel := context.WithTimeout(ctx, priceHookTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path)
	cmd.Stdin = bytes.NewReader(in)
	cmd.Env = []string{"PATH=" + env("PATH"), "HOME=" + userHome(env)}
	var out, errb capBuffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	cmd.WaitDelay = time.Second // a hook that leaves a child holding its pipes cannot hang askx
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return Rates{}, fmt.Errorf("no answer in %s", priceHookTimeout)
		}
		msg := err.Error()
		if line := firstLine(errb.buf.String(), 160); line != "" {
			msg += ": " + line
		}
		return Rates{}, errors.New(redactCommand(msg))
	}
	if out.over {
		return Rates{}, fmt.Errorf("bad output: more than %d bytes", priceHookMaxOutput)
	}
	return parseHookOutput(out.buf.Bytes(), m.Does)
}

// parseHookOutput reads the hook's answer: {in, out, cached} for a text model (cached is
// optional), {unit} for an image or video model.
func parseHookOutput(b []byte, does string) (Rates, error) {
	var raw struct {
		In     *float64 `json:"in"`
		Out    *float64 `json:"out"`
		Cached *float64 `json:"cached"`
		Unit   *float64 `json:"unit"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(b), &raw); err != nil {
		return Rates{}, errors.New("bad output: not a JSON object")
	}
	var r Rates
	need := func(name string, v *float64) error {
		switch {
		case v == nil:
			return fmt.Errorf("bad output: no %q", name)
		case *v < 0 || math.IsInf(*v, 0) || math.IsNaN(*v):
			return fmt.Errorf("bad output: %q is not a price", name)
		}
		return nil
	}
	if does == DoesImage || does == DoesVideo {
		if err := need("unit", raw.Unit); err != nil {
			return Rates{}, err
		}
		r.Unit = *raw.Unit
		return r, nil
	}
	for _, f := range []struct {
		name string
		v    *float64
	}{{"in", raw.In}, {"out", raw.Out}} {
		if err := need(f.name, f.v); err != nil {
			return Rates{}, err
		}
	}
	r.In, r.Out = *raw.In, *raw.Out
	if raw.Cached != nil {
		if err := need("cached", raw.Cached); err != nil {
			return Rates{}, err
		}
		r.Cached = *raw.Cached
	}
	return r, nil
}
