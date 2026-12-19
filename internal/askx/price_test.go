package askx

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// USD, the price order and the price hook (spec section 8, 16.2 and 16.11).

var tenAndFive = &testkit.Usage{In: 10, Out: 5}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

// hook writes an executable price hook that records what it is given on stdin (and keeps it in
// $IN for body), runs body, and sets price_hook to it. It returns the log of calls, one JSON
// line per run.
func (e *env) hook(body string) (path, log string) {
	e.t.Helper()
	if runtime.GOOS == "windows" {
		e.t.Skip("the price hook scripts here are shell scripts")
	}
	dir := e.t.TempDir()
	path, log = filepath.Join(dir, "price.sh"), filepath.Join(dir, "calls.log")
	script := "#!/bin/sh\nIN=$(cat)\nprintf '%s\\n' \"$IN\" >> '" + log + "'\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		e.t.Fatal(err)
	}
	e.vars["PATH"] = os.Getenv("PATH")
	e.top = append(e.top, "price_hook: "+path)
	e.write()
	return path, log
}

// hookCalls are the models a hook was asked about.
func hookCalls(t *testing.T, log string) []Model {
	t.Helper()
	b, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []Model
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.TrimSpace(l) == "" {
			continue
		}
		var m Model
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("the hook is given one JSON object: %q", l)
		}
		out = append(out, m)
	}
	return out
}

// ageCache makes every cached price this old.
func ageCache(t *testing.T, home string, by time.Duration) {
	t.Helper()
	c := loadPriceCache(home)
	for k, v := range c {
		v.FetchedAt = v.FetchedAt.Add(-by)
		c[k] = v
	}
	b, _ := json.Marshal(c)
	if err := os.WriteFile(priceCachePath(home), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestS8_Price_TheOrderIsReportedThenTheHookThenTheProfileThenTheDefault(t *testing.T) {
	var cost float64
	e := newEnv(t)
	llm := e.mockFunc("m", testkit.OpenAI, func(testkit.Request) testkit.Turn {
		return testkit.Turn{Text: "a", Usage: tenAndFive, Cost: cost}
	})
	withProfile := "{does: text, provider: openai, url: " + llm.URL() + ", model: mock-small, price: {in: 1000, out: 2000}}"
	bare := "{does: text, provider: openai, url: " + llm.URL() + ", model: mock-small}"
	e.profile("m", withProfile)
	e.hook(`echo '{"in":4000,"out":8000}'`)
	e.set("default_price: {in: 100, out: 200}")

	step := func(what string, wantUSD float64, wantSource string) {
		t.Helper()
		r, o := e.ask("", "go")
		if o.code != 0 || r.USDSource != wantSource || !near(r.USD, wantUSD) {
			t.Fatalf("%s: got $%v from %q, want $%v from %q (%+v)", what, r.USD, r.USDSource, wantUSD, wantSource, r)
		}
		if a := e.lastAudit(); a.USDSource != wantSource || !near(a.USD, wantUSD) {
			t.Fatalf("%s: the audit record says $%v from %q", what, a.USD, a.USDSource)
		}
	}

	cost = 0.5
	step("the cost the provider reported wins", 0.5, SourceReported)
	cost = 0
	step("then the hook", (10*4000+5*8000)/1e6, SourceHook)

	e.top = []string{"default_price: {in: 100, out: 200}"} // no hook
	e.write()
	step("then the profile's price", (10*1000+5*2000)/1e6, SourceProfile)

	e.profile("m", bare)
	step("then the default price", (10*100+5*200)/1e6, SourceDefault)

	e.top = nil
	e.write()
	step("and with nothing, the call is unpriced and says so", 0, SourceNone)
}

func TestS8_Price_AZeroRateIsNotAPriceSoAPlaceholderCannotSlipUnderAUsdLimit(t *testing.T) {
	e := newEnv(t)
	llm := e.mockOpts("m", testkit.OpenAI, "price: {in: 0, out: 0}", testkit.Turn{Text: "x", Usage: tenAndFive})
	e.set("default_price: {in: 0, out: 0}")
	r, o := e.ask("", "go")
	if o.code != 0 || r.USDSource != SourceNone || r.USD != 0 {
		t.Fatalf("with no USD limit the call runs, and is reported as unpriced: %+v", r)
	}
	hits := llm.Hits()
	r, o = e.ask("", "--budget", "$0.01", "go")
	if o.code != ExitConfig || llm.Hits() != hits || !strings.Contains(r.Error, "price") {
		t.Fatalf("a USD limit needs a price: nothing is counted as free: %+v %+v", r, o)
	}
}

func TestS8_Price_AnUnpricedProfileCannotRunUnderAUsdLimit(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("x"))
	r, o := e.ask("", "--budget", "$0.50", "hi")
	if o.code != ExitConfig || llm.Hits() != 0 || !strings.Contains(r.Error, `profiles.m.price`) {
		t.Fatalf("%+v %+v", r, o)
	}
	e.set("budget: {usd: 0.5}") // the same from the config
	if r, o := e.ask("", "hi"); o.code != ExitConfig || llm.Hits() != 0 {
		t.Fatalf("%+v %+v", r, o)
	}
	// a price anywhere in the order lifts it
	e.set("default_price: {in: 1, out: 1}")
	if r, o := e.ask("", "hi"); o.code != 0 || r.USDSource != SourceDefault {
		t.Fatalf("%+v %+v", r, o)
	}
}

func TestS8_Price_EveryProfileOfAFallbackChainNeedsAPriceUnderAUsdLimit(t *testing.T) {
	e := newEnv(t)
	a := e.mockOpts("a", testkit.OpenAI, "price: {in: 1, out: 1}, fallback: [b]", testkit.Turn{Status: 400, Error: "a is down"})
	e.mock("b", testkit.OpenAI, say("from b"))
	e.useDefault("text", "a")
	r, o := e.ask("", "--budget", "$1", "go")
	if o.code != ExitConfig || a.Hits() != 0 || !strings.Contains(r.Error, `"b"`) {
		t.Fatalf("a chain is refused before it spends, naming the profile with no price: %+v %+v", r, o)
	}
}

func TestS8_Price_AUsdLimitStopsTheRunAtExit4AndKeepsWhatItSpent(t *testing.T) {
	turns := []testkit.Turn{{Calls: []testkit.Call{bashEcho}, Usage: &testkit.Usage{In: 600, Out: 400}}, say("never")}
	for _, w := range testkit.Wires {
		t.Run(string(w), func(t *testing.T) {
			e := newEnv(t)
			llm := e.mockOpts("m", w, "price: {in: 10, out: 10}", turns...) // 1000 tokens cost $0.01
			r, o := e.ask("", "--budget", "$0.005", "go")
			if o.code != ExitIncomplete || r.Status != StatusIncomplete || llm.Hits() != 1 || r.Usage.Total != 1000 {
				t.Fatalf("%+v %+v", r, o)
			}
			if !near(r.USD, 0.01) || r.USDSource != SourceProfile || !strings.Contains(r.Error, "USD budget") || len(r.ToolCalls) != 0 {
				t.Fatalf("$0.01 spent against $0.005, and the tools of that turn did not run: %+v", r)
			}
			if a := e.lastAudit(); a.Exit != ExitIncomplete || !near(a.USD, 0.01) {
				t.Fatalf("%+v", a)
			}
			lines := e.ledgerLines(r.RunID)
			if lines[0] != `{"limits":{"tokens":1000000,"usd":0.005}}` || !strings.Contains(lines[1], `"usd":0.01`) {
				t.Fatalf("the ledger holds the limit and the spend: %v", lines)
			}
		})
	}
	e := newEnv(t)
	e.mockOpts("m", testkit.OpenAI, "price: {in: 10, out: 10}", say("fits"))
	if r, o := e.ask("", "--budget", "$0.5", "go"); o.code != 0 || r.Answer != "fits" {
		t.Fatalf("a run under the limit is untouched: %+v %+v", r, o)
	}
}

func TestS8_Price_CachedTokensAreChargedAtTheCachedRateAndItDefaultsToTheInRate(t *testing.T) {
	turn := testkit.Turn{Text: "ok", Usage: &testkit.Usage{In: 1000, Out: 100, Cached: 600}}
	for _, w := range testkit.Wires {
		t.Run(string(w), func(t *testing.T) {
			e := newEnv(t)
			e.mockOpts("m", w, "price: {in: 10, out: 20, cached: 1}", turn)
			r, _ := e.ask("", "go")
			if want := (400*10 + 600*1 + 100*20) / 1e6; !near(r.USD, want) {
				t.Fatalf("400 fresh at the in rate, 600 cached at the cached rate: $%v, want $%v", r.USD, want)
			}
			e2 := newEnv(t)
			e2.mockOpts("m", w, "price: {in: 10, out: 20}", turn)
			r, _ = e2.ask("", "go")
			if want := (1000*10 + 100*20) / 1e6; !near(r.USD, want) {
				t.Fatalf("without a cached rate the in rate applies: $%v, want $%v", r.USD, want)
			}
		})
	}
}

func TestS8_Price_AFallbackChainChargesEachAttemptAtItsOwnPrice(t *testing.T) {
	e := newEnv(t)
	e.mockOpts("a", testkit.OpenAI, "price: {in: 1000, out: 1000}, fallback: [b]",
		testkit.Turn{Calls: []testkit.Call{bashEcho}, Usage: tenAndFive}, testkit.Turn{Status: 400, Error: "a broke on turn two"})
	e.mockOpts("b", testkit.OpenAI, "price: {in: 10, out: 10}", testkit.Turn{Text: "from b", Usage: tenAndFive})
	e.useDefault("text", "a")
	r, o := e.ask("", "go")
	if o.code != 0 || r.Profile != "b" || r.Answer != "from b" || r.Usage.Total != 30 {
		t.Fatalf("%+v %+v", r, o)
	}
	if want := 15*1000/1e6 + 15*10/1e6; !near(r.USD, want) || r.USDSource != SourceProfile {
		t.Fatalf("what the failed attempt spent stays counted at its price: $%v, want $%v", r.USD, want)
	}
}

func TestS8_Price_TheUsdBudgetComesFromTheConfigAndAFlagOverridesIt(t *testing.T) {
	e := newEnv(t)
	e.set("budget: {usd: 0.001}")
	e.mockOpts("m", testkit.OpenAI, "price: {in: 10, out: 10}",
		testkit.Turn{Calls: []testkit.Call{bashEcho}, Usage: &testkit.Usage{In: 600, Out: 400}}, say("done"))
	if r, _ := e.ask("", "go"); r.ExitCode != ExitIncomplete {
		t.Fatalf("budget.usd in the config: %+v", r)
	}
	if r, _ := e.ask("", "--budget", "$1", "go"); r.ExitCode != 0 {
		t.Fatalf("a flag overrides it: %+v", r)
	}
}

func TestS8_Price_AMediaRateIsPerUnitAndZeroIsNotAPrice(t *testing.T) {
	img := Rates{Unit: 0.04}
	if !img.priced(DoesImage) || !img.priced(DoesVideo) || (Rates{}).priced(DoesImage) || (Rates{In: 3, Out: 15}).priced(DoesImage) {
		t.Fatal("an image or video rate is a unit price")
	}
	if !near(img.unitUSD(3), 0.12) {
		t.Fatalf("%v", img.unitUSD(3))
	}
	if (Rates{}).priced(DoesText) || !(Rates{In: 3}).priced(DoesText) || !(Rates{Out: 1}).priced(DoesText) || (Rates{Unit: 1}).priced(DoesText) {
		t.Fatal("a token rate prices text; zero prices nothing")
	}
}

// --- the hook ---------------------------------------------------------------------------------

func TestS8_Hook_IsAskedOncePerModelAndItsAnswerIsCachedForThePriceTtl(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, testkit.Turn{Text: "ok", Usage: tenAndFive})
	_, log := e.hook(`echo '{"in":3,"out":15,"cached":0.3}'`)

	for i := 0; i < 3; i++ {
		if r, o := e.ask("", "go"); o.code != 0 || r.USDSource != SourceHook || !near(r.USD, (10*3+5*15)/1e6) {
			t.Fatalf("run %d: %+v", i, r)
		}
	}
	calls := hookCalls(t, log)
	want := Model{Provider: "openai", Model: "mock-small", Does: "text", Profile: "m", URL: llm.URL()}
	if len(calls) != 1 || calls[0] != want {
		t.Fatalf("the hook runs once per model, not once per call, and is given the model on stdin: %+v", calls)
	}
	c := loadPriceCache(e.home)
	ent, ok := c["openai|mock-small|text"]
	if len(c) != 1 || !ok || ent.Rates != (Rates{In: 3, Out: 15, Cached: 0.3}) || time.Since(ent.FetchedAt) > time.Minute {
		t.Fatalf("cache/prices.json maps provider|model|does to the rates and when they were fetched: %+v", c)
	}

	ageCache(t, e.home, 25*time.Hour) // older than price_ttl, which is 24h
	e.ask("", "go")
	if got := len(hookCalls(t, log)); got != 2 {
		t.Fatalf("an answer older than price_ttl is asked for again: %d calls", got)
	}
}

func TestS8_Hook_PriceTtlIsConfigurable(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, testkit.Turn{Text: "ok", Usage: tenAndFive})
	_, log := e.hook(`echo '{"in":3,"out":15}'`)
	e.set("price_ttl: 2h")
	e.ask("", "go")
	ageCache(t, e.home, 90*time.Minute)
	e.ask("", "go")
	if got := len(hookCalls(t, log)); got != 1 {
		t.Fatalf("90 minutes is inside a 2h ttl: %d calls", got)
	}
	ageCache(t, e.home, 40*time.Minute)
	e.ask("", "go")
	if got := len(hookCalls(t, log)); got != 2 {
		t.Fatalf("130 minutes is not: %d calls", got)
	}
}

func TestS8_Hook_RunsWithACleanEnvironmentOfPathAndHome(t *testing.T) {
	t.Setenv("ASKX_TEST_LEAK", "leaked")
	e := newEnv(t)
	e.vars["SOME_API_KEY"] = "sk-not-for-the-hook"
	e.mock("m", testkit.OpenAI, testkit.Turn{Text: "ok", Usage: tenAndFive})
	envFile := filepath.Join(t.TempDir(), "env.txt")
	e.hook(`printf 'leak=%s key=%s home=%s path=%s\n' "$ASKX_TEST_LEAK" "$SOME_API_KEY" "$HOME" "$PATH" > '` + envFile + `'
echo '{"in":3,"out":15}'`)
	if r, o := e.ask("", "go"); o.code != 0 || r.USDSource != SourceHook {
		t.Fatalf("%+v", r)
	}
	b, _ := os.ReadFile(envFile)
	if got, want := strings.TrimSpace(string(b)), "leak= key= home="+e.home+" path="+os.Getenv("PATH"); got != want {
		t.Fatalf("the hook gets PATH and HOME and nothing else:\n got %q\nwant %q", got, want)
	}
}

func TestS8_Hook_AFailingHookUsesTheLastCachedAnswerAndTheFailureIsInTheAudit(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, testkit.Turn{Text: "ok", Usage: tenAndFive})
	path, _ := e.hook(`echo '{"in":3,"out":15}'`)
	if r, _ := e.ask("", "go"); r.USDSource != SourceHook {
		t.Fatalf("%+v", r)
	}
	ageCache(t, e.home, 48*time.Hour)
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho 'upstream is down' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r, o := e.ask("", "go")
	if o.code != 0 || r.USDSource != SourceHook || !near(r.USD, (10*3+5*15)/1e6) {
		t.Fatalf("a hook that fails does not stop the call: the last cached answer stands in: %+v", r)
	}
	w := e.lastAudit().Warnings
	if len(w) != 1 || !strings.Contains(w[0], "price hook failed") || !strings.Contains(w[0], "upstream is down") || !strings.Contains(w[0], "cached") {
		t.Fatalf("the failure is recorded in the audit log: %v", w)
	}
}

func TestS8_Hook_AFailingHookWithNothingCachedFallsThroughToTheNextStep(t *testing.T) {
	cases := map[string]string{
		"an error":         "exit 3",
		"nothing":          "true",
		"not json":         "echo 'three dollars'",
		"no out":           `echo '{"in":3}'`,
		"a negative price": `echo '{"in":-3,"out":1}'`,
		"a unit for text":  `echo '{"unit":0.04}'`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.mockOpts("m", testkit.OpenAI, "price: {in: 1000, out: 2000}", testkit.Turn{Text: "ok", Usage: tenAndFive})
			e.hook(body)
			r, o := e.ask("", "go")
			if o.code != 0 || r.USDSource != SourceProfile || !near(r.USD, (10*1000+5*2000)/1e6) {
				t.Fatalf("with no cached answer the profile's price is used: %+v", r)
			}
			if w := e.lastAudit().Warnings; len(w) != 1 || !strings.Contains(w[0], "price hook failed") {
				t.Fatalf("and the failure is in the audit record: %v", w)
			}
			if len(loadPriceCache(e.home)) != 0 {
				t.Fatalf("a failed answer is not cached")
			}
		})
	}
}

func TestS8_Hook_ATimeoutIsAFailure(t *testing.T) {
	old := priceHookTimeout
	priceHookTimeout = 150 * time.Millisecond
	t.Cleanup(func() { priceHookTimeout = old })
	e := newEnv(t)
	e.mockOpts("m", testkit.OpenAI, "price: {in: 1000, out: 2000}", testkit.Turn{Text: "ok", Usage: tenAndFive})
	e.hook("exec sleep 30")
	start := time.Now()
	r, o := e.ask("", "go")
	if time.Since(start) > 10*time.Second {
		t.Fatal("askx waited for a hook that never answered")
	}
	if o.code != 0 || r.USDSource != SourceProfile {
		t.Fatalf("%+v", r)
	}
	if w := e.lastAudit().Warnings; len(w) != 1 || !strings.Contains(w[0], "no answer in") {
		t.Fatalf("%v", w)
	}
}

func TestS8_Hook_AnAnswerOfZeroIsNoPriceAndFallsThrough(t *testing.T) {
	e := newEnv(t)
	e.mockOpts("m", testkit.OpenAI, "price: {in: 1000, out: 2000}", testkit.Turn{Text: "ok", Usage: tenAndFive})
	e.hook(`echo '{"in":0,"out":0}'`)
	if r, _ := e.ask("", "go"); r.USDSource != SourceProfile {
		t.Fatalf("%+v", r)
	}
}

func TestS8_Hook_IsAPathItIsRunAsGivenNeverLookedUpOnPath(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	e.set("price_hook: price.sh")
	r, o := e.cmd("config")
	if o.code != ExitConfig || !strings.Contains(r["error"].(string), "price_hook") {
		t.Fatalf("%v %+v", r, o)
	}
}

func TestS8_Hook_ATildePathStartsAtTheHomeDirectory(t *testing.T) {
	if got := expandHookPath("~/bin/price.sh", func(k string) string { return map[string]string{"HOME": "/home/me"}[k] }); got != filepath.Join("/home/me", "bin/price.sh") {
		t.Fatalf("%q", got)
	}
	if !hookPathOK("~/x") || !hookPathOK("/x/y") || hookPathOK("x") || hookPathOK("./x") {
		t.Fatal("an absolute path or ~/")
	}
}

func TestS8_Hook_AnImageOrVideoAnswerIsAUnit(t *testing.T) {
	r, err := parseHookOutput([]byte(`{"unit":0.04}`), DoesImage)
	if err != nil || r != (Rates{Unit: 0.04}) {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := parseHookOutput([]byte(`{"in":1,"out":2}`), DoesVideo); err == nil {
		t.Fatal("a token price is not an answer for a video model")
	}
	if _, err := parseHookOutput([]byte(`{"unit":0.04}`), DoesText); err == nil {
		t.Fatal("a unit price is not an answer for a text model")
	}
	r, err = parseHookOutput([]byte(` {"in":3,"out":15} `), DoesText)
	if err != nil || r != (Rates{In: 3, Out: 15}) {
		t.Fatalf("cached is optional: %+v %v", r, err)
	}
}

// --- the library's price function --------------------------------------------------------------

func TestS8_Price_ALibraryFunctionStandsInForTheHookAndSharesItsCache(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, testkit.Turn{Text: "ok", Usage: tenAndFive})
	var asked []Model
	c, err := New(WithHome(e.home), WithEnv(func(k string) string { return e.vars[k] }), WithPrice(func(m Model) (Rates, bool) {
		asked = append(asked, m)
		return Rates{In: 3, Out: 15}, true
	}))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		r, err := c.Ask(context.Background(), "go")
		if err != nil || r.USDSource != SourceHook || !near(r.USD, (10*3+5*15)/1e6) {
			t.Fatalf("%+v %v", r, err)
		}
	}
	if len(asked) != 1 || asked[0].Model != "mock-small" || asked[0].URL != llm.URL() {
		t.Fatalf("the function is asked once per model, through the same cache: %+v", asked)
	}
	if _, ok := loadPriceCache(e.home)["openai|mock-small|text"]; !ok {
		t.Fatal("its answer is in cache/prices.json")
	}

	// a function that has no price for the model falls through to the profile's
	e2 := newEnv(t)
	e2.mockOpts("m", testkit.OpenAI, "price: {in: 1000, out: 2000}", testkit.Turn{Text: "ok", Usage: tenAndFive})
	c2, err := New(WithHome(e2.home), WithEnv(func(k string) string { return e2.vars[k] }), WithPrice(func(Model) (Rates, bool) { return Rates{}, false }))
	if err != nil {
		t.Fatal(err)
	}
	if r, err := c2.Ask(context.Background(), "go"); err != nil || r.USDSource != SourceProfile {
		t.Fatalf("%+v %v", r, err)
	}
	if len(loadPriceCache(e2.home)) != 0 {
		t.Fatal("a model the function cannot price is not cached")
	}
}

// --- askx config price ------------------------------------------------------------------------

func TestS8_ConfigPrice_ShowsTheCacheAndWhereEachRateCameFrom(t *testing.T) {
	e := newEnv(t)
	llm := testkit.NewLLM(t, testkit.OpenAI, say("x"))
	for name, extra := range map[string]string{
		"hooked": "model: hooked-model",
		"own":    "model: own-model, price: {in: 5, out: 6}",
		"bare":   "model: bare-model",
	} {
		e.profile(name, "{does: text, provider: openai, url: "+llm.URL()+", "+extra+"}")
	}
	_, log := e.hook(`case "$IN" in *hooked-model*) echo '{"in":3,"out":15,"cached":0.3}' ;; *) echo nope >&2; exit 1 ;; esac`)

	type row struct {
		Profile, Model, Source string
		Rates                  Rates
	}
	show := func(args ...string) (rows map[string]row, cache []map[string]any, v map[string]any) {
		t.Helper()
		v, o := e.cmd(append([]string{"config", "price"}, args...)...)
		if o.code != 0 || v["status"] != "ok" {
			t.Fatalf("%v %+v", v, o)
		}
		rows = map[string]row{}
		b, _ := json.Marshal(v["profiles"])
		var list []row
		if err := json.Unmarshal(b, &list); err != nil {
			t.Fatal(err)
		}
		for _, r := range list {
			rows[r.Profile] = r
		}
		for _, c := range v["cache"].([]any) {
			cache = append(cache, c.(map[string]any))
		}
		return rows, cache, v
	}

	rows, cache, v := show()
	if rows["hooked"].Source != SourceHook || rows["hooked"].Rates != (Rates{In: 3, Out: 15, Cached: 0.3}) ||
		rows["own"].Source != SourceProfile || rows["own"].Rates != (Rates{In: 5, Out: 6}) ||
		rows["bare"].Source != SourceNone || rows["bare"].Rates != (Rates{}) {
		t.Fatalf("where each rate came from: %+v", rows)
	}
	if len(cache) != 1 || cache[0]["model"] != "hooked-model" || cache[0]["provider"] != "openai" || cache[0]["does"] != "text" || cache[0]["fresh"] != true {
		t.Fatalf("what is cached: %v", cache)
	}
	if v["hook"] == "" || v["ttl"] != "24h0m0s" || len(v["warnings"].([]any)) != 2 {
		t.Fatalf("the hook, the ttl, and the two models it could not price: %v", v)
	}

	asked := func() int {
		n := 0
		for _, m := range hookCalls(t, log) {
			if m.Model == "hooked-model" {
				n++
			}
		}
		return n
	}
	show()
	if asked() != 1 {
		t.Fatalf("a cached answer is not asked for again: %d", asked())
	}
	show("--refresh")
	if asked() != 2 {
		t.Fatalf("--refresh clears the cache, so the hook is asked again: %d", asked())
	}

	e.set("default_price: {in: 1, out: 2}")
	if rows, _, _ := show(); rows["bare"].Source != SourceDefault || rows["bare"].Rates != (Rates{In: 1, Out: 2}) {
		t.Fatalf("%+v", rows["bare"])
	}
	if _, o := e.cmd("config", "price", "--nope"); o.code != ExitUsage {
		t.Fatalf("%+v", o)
	}
}

func TestS8_Price_AProfileBudgetInUsdLowersTheLimitAndAFlagOverridesIt(t *testing.T) {
	e := newEnv(t)
	llm := testkit.NewLLM(t, testkit.OpenAI, testkit.Turn{Calls: []testkit.Call{bashEcho}, Usage: &testkit.Usage{In: 600, Out: 400}}, say("done"))
	e.profile("m", "{does: text, provider: openai, url: "+llm.URL()+", model: m, price: {in: 10, out: 10}, budget: {usd: 0.005}}")
	if r, _ := e.ask("", "go"); r.ExitCode != ExitIncomplete || !strings.Contains(r.Error, "USD budget") {
		t.Fatalf("the profile's USD budget holds with no limit in the config: %+v", r)
	}
	if r, _ := e.ask("", "--budget", "$1", "go"); r.ExitCode != 0 {
		t.Fatalf("a flag overrides it: %+v", r)
	}
}

func TestS8_Price_AnAgentBudgetInUsdLowersTheLimitToo(t *testing.T) {
	e := newEnv(t)
	llm := testkit.NewLLM(t, testkit.OpenAI, testkit.Turn{Calls: []testkit.Call{bashEcho}, Usage: &testkit.Usage{In: 600, Out: 400}}, say("done"))
	e.profile("m", "{does: text, provider: openai, url: "+llm.URL()+", model: m, price: {in: 10, out: 10}}")
	e.globalAgent("cheap", agentFile("does: text\ndescription: d\nbudget: {usd: 0.005}", "Be cheap."))
	if r, _ := e.ask("", "@cheap", "go"); r.ExitCode != ExitIncomplete || !strings.Contains(r.Error, "USD budget") {
		t.Fatalf("an agent may lower the USD limit: %+v", r)
	}
	if r, _ := e.ask("", "--budget", "$1", "@cheap", "go"); r.ExitCode != 0 {
		t.Fatalf("and a flag overrides it: %+v", r)
	}
}
