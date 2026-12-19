package askx

import (
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// --- askx config ------------------------------------------------------------------------------

func TestS16_0_Config_PrintsTheEffectiveConfigWithDefaultsFilledInAndNoSecrets(t *testing.T) {
	e := newEnv(t)
	e.profile("hook", "{does: text, provider: cli, command: /bin/true, env: {MY_API_TOKEN: sk-live-do-not-print, PLAIN: visible, REF: '${HOME}/x'}}")
	o := e.run("", "config")
	if o.code != 0 {
		t.Fatalf("%+v", o)
	}
	for _, want := range []string{"approve: deny", "tools: standard", "tokens: 1m", "depth: 3", "keep_days: 30", "deny_list: \"on\"", "PLAIN: visible"} {
		if !strings.Contains(o.stdout, want) && !strings.Contains(o.stdout, strings.Replace(want, `"on"`, "on", 1)) {
			t.Errorf("%q missing from:\n%s", want, o.stdout)
		}
	}
	if strings.Contains(o.stdout, "sk-live-do-not-print") || !strings.Contains(o.stdout, "[set, hidden]") {
		t.Fatalf("a secret-looking env value is hidden:\n%s", o.stdout)
	}
}

func TestS16_0_Config_GetAndSetRoundTrip(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	if o := e.run("", "config", "get", "budget.tokens"); o.code != 0 || o.stdout != "1m\n" {
		t.Fatalf("a key that is not set prints its default: %+v", o)
	}
	if o := e.run("", "config", "set", "budget.tokens", "2m"); o.code != 0 {
		t.Fatalf("%+v", o)
	}
	if o := e.run("", "config", "get", "budget.tokens"); o.stdout != "2m\n" {
		t.Fatalf("%+v", o)
	}
	for key, val := range map[string]string{"approve": "bypass", "tools": "none", "depth": "5", "audit.content": "true", "audit.keep_days": "7",
		"defaults.text": "m", "decide.yes": "0.9", "price_ttl": "12h", "profiles.m.model": "other-model"} {
		if o := e.run("", "config", "set", key, val); o.code != 0 {
			t.Fatalf("set %s %s: %+v", key, val, o)
		}
		if o := e.run("", "config", "get", key); o.code != 0 || strings.TrimSpace(o.stdout) != val {
			t.Fatalf("get %s: %+v, want %q", key, o, val)
		}
	}
	// the change reaches the next call
	r, _ := e.ask("", "hi")
	if r.Model != "other-model" {
		t.Fatalf("model = %q", r.Model)
	}
	if o := e.run("", "config", "get", "profiles"); !strings.Contains(o.stdout, "other-model") {
		t.Fatalf("a mapping prints as YAML: %+v", o)
	}
}

func TestS16_1_Config_SetKeepsTheCommentsAndTheFileMode(t *testing.T) {
	e := newEnv(t)
	body := "# my askx config\napprove: deny   # never loosen this\nbudget:\n  tokens: 1m # per run\n"
	if err := os.WriteFile(configPath(e.home), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if o := e.run("", "config", "set", "budget.tokens", "3m"); o.code != 0 {
		t.Fatalf("%+v", o)
	}
	raw, _ := os.ReadFile(configPath(e.home))
	for _, want := range []string{"# my askx config", "# never loosen this", "# per run", "tokens: 3m"} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("%q lost:\n%s", want, raw)
		}
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(configPath(e.home)); st.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v", st.Mode().Perm())
		}
	}
}

func TestS16_0_Config_ASetThatWouldBreakTheConfigChangesNothing(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	before, _ := os.ReadFile(configPath(e.home))
	for _, c := range [][]string{
		{"approve", "maybe"}, {"tools", "everything"}, {"budget.tokens", "lots"}, {"depth", "-1"}, {"defaults.text", "no-such-profile"},
	} {
		if o := e.run("", "config", "set", c[0], c[1]); o.code != ExitConfig {
			t.Errorf("set %v: %+v", c, o)
		}
	}
	if after, _ := os.ReadFile(configPath(e.home)); string(after) != string(before) {
		t.Fatalf("the file changed:\n%s\nvs\n%s", before, after)
	}
	for _, c := range [][]string{{"get", "no.such.key"}, {"set", "no.such.key", "1"}, {"get"}, {"set", "approve"}, {"frob"}} {
		if o := e.run("", append([]string{"config"}, c...)...); o.code != ExitUsage {
			t.Errorf("config %v: %+v", c, o)
		}
	}
}

// --- askx profile -----------------------------------------------------------------------------

func TestS16_0_Profile_AddListShowRemove(t *testing.T) {
	e := newEnv(t)
	llm := testkit.NewLLM(t, testkit.OpenAI, say("x"))
	m, o := e.cmd("profile", "add", "p1", "--does", "text", "--provider", "openai", "--url", llm.URL(), "--model", "m1", "--key-env", "ASKX_TEST_KEY",
		"--description", "first", "--budget", "200k", "--budget", "$2", "--timeout", "90s", "--tools", "none")
	if o.code != 0 || m["default"] != true {
		t.Fatalf("the first profile of a type becomes the default: %+v", m)
	}
	m, o = e.cmd("profile", "add", "p2", "--does", "text", "--provider", "anthropic", "--model", "m2", "--fallback", "p1")
	if o.code != 0 || m["default"] != false {
		t.Fatalf("the second one does not: %+v", m)
	}
	if o := e.run("", "profile", "add", "p2", "--does", "text", "--provider", "openai"); o.code != ExitConfig {
		t.Fatalf("a duplicate: %+v", o)
	}
	for _, bad := range [][]string{
		{"add", "p3", "--does", "text"},                         // no provider
		{"add", "p3", "--does", "poem", "--provider", "openai"}, // bad does
		{"add", "p3", "--does", "text", "--provider", "nosuch"}, // bad provider
		{"add", "p3", "--does", "text", "--provider", "openai", "--url", llm.URL(), "--key-env", "sk-live-abcdefghijklmnop"}, // a key, not a name
		{"add", "p3", "--does", "text", "--provider", "openai", "--url", llm.URL(), "--fallback", "nobody"},
	} {
		if o := e.run("", append([]string{"profile"}, bad...)...); o.code != ExitConfig {
			t.Errorf("%v: %+v", bad, o)
		}
	}
	if o := e.run("", "profile", "add", "p3", "--nosuchflag"); o.code != ExitUsage {
		t.Fatalf("%+v", o)
	}
	if _, err := os.Stat(configPath(e.home)); err != nil {
		t.Fatal(err)
	}

	m, _ = e.cmd("profile", "list")
	rows, _ := m["profiles"].([]any)
	if len(rows) != 2 {
		t.Fatalf("%v", m)
	}
	r0 := rows[0].(map[string]any)
	if r0["name"] != "p1" || r0["does"] != "text" || r0["provider"] != "openai" || r0["model"] != "m1" || r0["endpoint"] != llm.URL() ||
		r0["description"] != "first" || len(r0["default_for"].([]any)) != 1 {
		t.Fatalf("row = %v", r0)
	}
	if fb := rows[1].(map[string]any)["fallback"].([]any); len(fb) != 1 || fb[0] != "p1" {
		t.Fatalf("row = %v", rows[1])
	}

	m, _ = e.cmd("profile", "show", "p1")
	p := m["profile"].(map[string]any)
	if p["key_env"] != "ASKX_TEST_KEY" || p["timeout"] != "90s" || p["tools"] != "none" || p["budget"].(map[string]any)["tokens"] != "200k" || p["budget"].(map[string]any)["usd"] != "2" {
		t.Fatalf("profile = %v", p)
	}

	if o := e.run("", "profile", "remove", "p1"); o.code != ExitConfig || !strings.Contains(o.stderr+o.stdout, "defaults.text") {
		t.Fatalf("the default of a type cannot be removed: %+v", o)
	}
	e.run("", "config", "set", "defaults.text", "p2")
	if o := e.run("", "profile", "remove", "p1"); o.code != ExitConfig || !strings.Contains(o.stderr+o.stdout, "profiles.p2.fallback") {
		t.Fatalf("a fallback target cannot be removed: %+v", o)
	}
	if o := e.run("", "profile", "remove", "p2"); o.code != ExitConfig {
		t.Fatalf("p2 is the default now: %+v", o)
	}
	for _, c := range [][]string{{"show", "nobody"}, {"remove", "nobody"}, {"test", "nobody"}} {
		if o := e.run("", append([]string{"profile"}, c...)...); o.code != ExitConfig {
			t.Errorf("%v: %+v", c, o)
		}
	}
	if o := e.run("", "profile", "show"); o.code != ExitUsage {
		t.Fatalf("%+v", o)
	}
}

func TestS16_0_Profile_AddMapsEveryFlagToAField(t *testing.T) {
	e := newEnv(t)
	o := e.run("", "profile", "add", "full", "--does", "text", "--provider", "cli", "--command", "/bin/echo", "--arg", "-n", "--arg", "x",
		"--env", "A=1", "--env", "B=2", "--mcp", "/tmp/mcp.json", "--skills", "/tmp/s1", "--skills", "/tmp/s2",
		"--price", "in=3,out=15,cached=0.3", "--model", "mm")
	if o.code != 0 {
		t.Fatalf("%+v", o)
	}
	o = e.run("", "profile", "add", "pic", "--does", "image", "--provider", "openai", "--model", "gpt-image-1", "--key-env", "OPENAI_API_KEY",
		"--cost", "1k", "--price", "unit=0.04")
	if o.code != 0 {
		t.Fatalf("%+v", o)
	}
	for key, want := range map[string]string{
		"profiles.full.command": "/bin/echo", "profiles.full.env.A": "1", "profiles.full.env.B": "2", "profiles.full.mcp": "/tmp/mcp.json",
		"profiles.full.price.in": "3", "profiles.full.price.out": "15", "profiles.full.price.cached": "0.3", "profiles.full.model": "mm",
		"profiles.pic.cost": "1k", "profiles.pic.price.unit": "0.04", "defaults.image": "pic", "defaults.text": "full",
	} {
		if got := e.run("", "config", "get", key); strings.TrimSpace(got.stdout) != want {
			t.Errorf("%s = %q, want %q", key, got.stdout, want)
		}
	}
	if got := e.run("", "config", "get", "profiles.full.args"); !strings.Contains(got.stdout, "-n") || !strings.Contains(got.stdout, "x") {
		t.Errorf("args: %q", got.stdout)
	}
	if got := e.run("", "config", "get", "profiles.full.skills"); !strings.Contains(got.stdout, "/tmp/s1") || !strings.Contains(got.stdout, "/tmp/s2") {
		t.Errorf("skills: %q", got.stdout)
	}
	if o := e.run("", "profile", "add", "bad", "--does", "text", "--provider", "openai", "--url", "http://x/v1", "--price", "in=lots"); o.code != ExitUsage {
		t.Fatalf("a price that is not a number is a usage error: %+v", o)
	}
	if o := e.run("", "profile", "add", "bad", "--does", "text", "--provider", "openai", "--url", "http://x/v1", "--cost", "1k"); o.code != ExitConfig {
		t.Fatalf("a cost per unit belongs to an image or video profile: %+v", o)
	}
}

func TestS16_0_Profile_ShowHidesASecretLookingEnvValue(t *testing.T) {
	e := newEnv(t)
	e.run("", "profile", "add", "p", "--does", "text", "--provider", "cli", "--command", "/bin/true",
		"--env", "MY_API_TOKEN=supersecret", "--env", "PLAIN_VAR=visible", "--env", "FROM_ENV=${SOMETHING}")
	for _, args := range [][]string{{"profile", "show", "p"}, {"config"}} {
		o := e.run("", args...)
		if strings.Contains(o.stdout, "supersecret") || !strings.Contains(o.stdout, "visible") ||
			!strings.Contains(o.stdout, "[set, hidden]") || !strings.Contains(o.stdout, "${SOMETHING}") {
			t.Fatalf("%v: a hidden value is marked, a plain one and a reference stay readable:\n%s", args, o.stdout)
		}
	}
	if o := e.run("", "profile", "list"); strings.Contains(o.stdout, "supersecret") {
		t.Fatalf("%s", o.stdout)
	}
}

func TestS16_3_Profile_ACPWithoutACommandIsRefusedAndNothingIsWritten(t *testing.T) {
	e := newEnv(t)
	for _, provider := range []string{"acp", "cli", "claude-acp", "copilot-acp"} {
		o := e.run("", "profile", "add", "bad", "--does", "text", "--provider", provider)
		if o.code != ExitConfig || !strings.Contains(o.stdout+o.stderr, "command") {
			t.Errorf("%s: %+v", provider, o)
		}
	}
	if _, err := os.Stat(configPath(e.home)); err == nil {
		t.Fatal("a refused profile must not create the config")
	}
	for _, provider := range []string{"devin-acp", "claude-cli"} { // a preset knows its command
		if o := e.run("", "profile", "add", provider+"-p", "--does", "text", "--provider", provider); o.code != 0 {
			t.Errorf("%s: %+v", provider, o)
		}
	}
}

func TestS16_0_Profile_TestChecksThenMakesOneLiveCall(t *testing.T) {
	e := newEnv(t)
	llm := e.mock("m", testkit.OpenAI, say("ok"))
	m, o := e.cmd("profile", "test", "m")
	live, _ := m["live"].(map[string]any)
	if o.code != 0 || m["status"] != "ok" || live["ok"] != true || live["reply"] != "ok" || llm.Hits() != 1 {
		t.Fatalf("%+v hits %d", m, llm.Hits())
	}
	if n := len(llm.Last().ToolNames()); n != 0 {
		t.Fatalf("the live call is a bare model call, got tools %v", llm.Last().ToolNames())
	}

	e.profile("nokey", "{does: text, provider: openai, url: "+llm.URL()+", model: m, key_env: ASKX_TEST_UNSET_KEY}")
	m, o = e.cmd("profile", "test", "nokey")
	if o.code != ExitConfig || m["status"] != "error" || llm.Hits() != 1 {
		t.Fatalf("a failed check stops before the live call: %+v hits %d", m, llm.Hits())
	}
}

func TestS16_0_Profile_ModelsListsWhatAnOpenAIEndpointOffers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			w.WriteHeader(404)
			return
		}
		w.Write([]byte(`{"data":[{"id":"alpha"},{"id":"beta"}]}`))
	}))
	defer srv.Close()
	e := newEnv(t)
	e.profile("m", "{does: text, provider: openai, url: "+srv.URL+"/v1, model: alpha}")
	m, o := e.cmd("profile", "models", "m")
	if o.code != 0 || m["count"] != float64(2) || m["current"] != "alpha" {
		t.Fatalf("%+v", m)
	}
	e.profile("a", "{does: text, provider: anthropic, model: x}")
	if o := e.run("", "profile", "models", "a"); o.code != ExitUsage {
		t.Fatalf("a provider that cannot list models is a usage error: %+v", o)
	}
}

// --- askx session and askx audit --------------------------------------------------------------

func TestS16_0_Session_ListAndDelete(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("a"))
	e.run("", "--session", "s1", "one")
	e.run("", "--session", "s2", "two")
	e.run("", "three") // no session: nothing is stored
	m, _ := e.cmd("session", "list")
	list, _ := m["sessions"].([]any)
	if len(list) != 2 {
		t.Fatalf("%v", m)
	}
	if s := list[0].(map[string]any); (s["id"] != "s1" && s["id"] != "s2") || s["updated_at"] == nil {
		t.Fatalf("%v", s)
	}
	m, _ = e.cmd("session", "list", "--long")
	for _, it := range m["sessions"].([]any) {
		if it.(map[string]any)["messages"].(float64) < 2 {
			t.Fatalf("the prompt and the answer: %v", it)
		}
	}
	if o := e.run("", "session", "delete", "s1"); o.code != 0 {
		t.Fatalf("%+v", o)
	}
	m, _ = e.cmd("session", "list")
	if len(m["sessions"].([]any)) != 1 {
		t.Fatalf("%v", m)
	}
	if o := e.run("", "session", "delete", "s1"); o.code != 0 {
		t.Fatalf("deleting what is not there is not an error: %+v", o)
	}
	if o := e.run("", "session", "delete"); o.code != ExitUsage {
		t.Fatalf("%+v", o)
	}
	if o := e.run("", "session", "bogus"); o.code != ExitUsage {
		t.Fatalf("%+v", o)
	}
}

func TestS16_10_Audit_ListAndShow(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	r, _ := e.ask("", "hi")
	m, o := e.cmd("audit")
	recs, _ := m["records"].([]any)
	if o.code != 0 || len(recs) != 1 {
		t.Fatalf("%v", m)
	}
	rec := recs[0].(map[string]any)
	for _, k := range []string{"ts", "run_id", "call_id", "profile", "provider", "model", "type", "tools", "approve", "duration_ms", "status", "exit", "usage"} {
		if _, ok := rec[k]; !ok {
			t.Errorf("record lacks %s: %v", k, rec)
		}
	}
	if _, ok := rec["prompt"]; ok {
		t.Error("content is logged only when audit.content is on")
	}
	m, o = e.cmd("audit", "show", r.RunID)
	if o.code != 0 || len(m["records"].([]any)) != 1 {
		t.Fatalf("%v", m)
	}
	if o := e.run("", "audit", "show", "nosuchrun"); o.code != ExitError {
		t.Fatalf("%+v", o)
	}
	if o := e.run("", "audit", "frob"); o.code != ExitUsage {
		t.Fatalf("%+v", o)
	}
}

func TestS16_10_Audit_OldRecordsAreRemovedAfterKeepDays(t *testing.T) {
	e := newEnv(t)
	e.mock("m", testkit.OpenAI, say("x"))
	e.set("audit: {keep_days: 1}")
	old := e.home + "/audit/2000-01-01.jsonl"
	os.MkdirAll(e.home+"/audit", 0o755)
	os.WriteFile(old, []byte(`{"ts":"2000-01-01T00:00:00Z"}`+"\n"), 0o600)
	e.run("", "hi")
	if _, err := os.Stat(old); err == nil {
		t.Fatal("a record older than keep_days must be removed")
	}
	if len(e.auditRecords()) != 1 {
		t.Fatal("today's record must stay")
	}
}
