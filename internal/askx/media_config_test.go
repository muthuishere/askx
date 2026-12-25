package askx

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
	tn "github.com/muthuishere/toolnexus/golang"
)

// How a media profile reaches its ToolNexus client (spec sections 16.2 and 16.3): the model, the
// URL, the key, the time it may take, and the providers there are.

func TestS16_3_Media_TheProfileReachesItsClientAsWritten(t *testing.T) {
	m := newMediaEnv(t)
	m.vars["IMG_MODEL"] = "flux-from-env"
	m.profile("pic", "{does: image, provider: fal, model: '${IMG_MODEL}', url: 'https://fal.example/v1', key_env: FAL_API_KEY, timeout: 90s, price: {unit: 0.04}}")
	r, o := m.ask("", "x", "-o", "a.png")
	if o.code != ExitOK || r.Model != "flux-from-env" {
		t.Fatalf("%+v", r)
	}
	cfgs := m.configs()
	if len(cfgs) != 1 {
		t.Fatalf("%d clients were built", len(cfgs))
	}
	c := cfgs[0]
	if c.Model != "flux-from-env" || c.URL != "https://fal.example/v1" || c.Key != mediaKey {
		t.Fatalf("%+v", c)
	}
	if c.Loop.TimeoutMs != 90_000 {
		t.Fatalf("timeout reaches the polling loop: %d ms", c.Loop.TimeoutMs)
	}
	// a direct call takes the file in the reply: nothing is saved anywhere but at -o
	if c.Gather.Mode != "inline" {
		t.Fatalf("gather = %+v", c.Gather)
	}

	r, o = m.ask("", "x", "-o", "b.png", "--model", "flux-other")
	if o.code != ExitOK || r.Model != "flux-other" {
		t.Fatalf("%+v", r)
	}
	if cfgs := m.configs(); len(cfgs) != 2 || cfgs[1].Model != "flux-other" {
		t.Fatalf("--model reaches the client: %+v", cfgs)
	}
}

func TestS16_3_Media_TheKeyIsReadFromTheEnvironmentOrTheEnvFileOfTheHome(t *testing.T) {
	m := newMediaEnv(t)
	delete(m.vars, "FAL_API_KEY")
	if err := os.WriteFile(filepath.Join(m.home, ".env"), []byte("FAL_API_KEY=from-the-env-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, o := m.ask("", "x", "-o", "a.png"); o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	if cfgs := m.configs(); len(cfgs) != 1 || cfgs[0].Key != "from-the-env-file" {
		t.Fatalf("%+v", cfgs)
	}
	m.vars["FAL_API_KEY"] = "from-the-process"
	if r, o := m.ask("", "x", "-o", "b.png"); o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	if cfgs := m.configs(); len(cfgs) != 2 || cfgs[1].Key != "from-the-process" {
		t.Fatalf("the process environment wins over the file: %+v", cfgs)
	}
}

func TestS16_3_Media_AMissingKeyIsExitThreeAndNamesTheVariableBeforeAnythingIsMade(t *testing.T) {
	m := newMediaEnv(t)
	delete(m.vars, "FAL_API_KEY")
	r, o := m.ask("", "x", "-o", "a.png")
	if o.code != ExitConfig || !strings.Contains(r.Error, "FAL_API_KEY") || !strings.Contains(r.Error, "sec set FAL_API_KEY") {
		t.Fatalf("%+v", r)
	}
	if len(m.configs()) != 0 || len(m.mock.Calls()) != 0 {
		t.Fatal("a client was built, or a generation was asked for, without a key")
	}
	if _, err := os.Stat(m.path("a.png")); err == nil {
		t.Fatal("a file was written")
	}

	// a profile that names no key_env reads the variable its provider's client reads
	for provider, want := range map[string]string{
		"openai": "OPENAI_API_KEY", "openrouter": "OPENROUTER_API_KEY", "fal": "FAL_API_KEY", "a2e": "A2E_API_KEY",
	} {
		e := newEnv(t)
		e.profile("p", "{does: image, provider: "+provider+", model: m}")
		e.useDefault("image", "p")
		r, o := e.ask("", "x", "-o", "a.png")
		if o.code != ExitConfig || !strings.Contains(r.Error, want) {
			t.Fatalf("%s: %+v", provider, r)
		}
	}
}

func TestS16_3_Media_EveryProviderHasAClientThatMakesWhatTheTableSaysAndNothingElse(t *testing.T) {
	for provider, does := range mediaProviders {
		f := mediaFactories[provider]
		if f == nil {
			t.Fatalf("provider %s is in the table of 16.3 and has no client", provider)
		}
		c, err := f(tn.MediaConfig{Key: "k"})
		if err != nil {
			t.Fatalf("%s: %v", provider, err)
		}
		for _, verb := range []string{DoesImage, DoesVideo} {
			if got, want := c.Supports(verb), slices.Contains(does, verb); got != want {
				t.Errorf("provider %s: the client makes %s = %v, the table of 16.3 says %v", provider, verb, got, want)
			}
		}
	}
	for provider := range mediaFactories {
		if _, ok := mediaProviders[provider]; !ok {
			t.Errorf("provider %s has a client and is not in the table of 16.3", provider)
		}
	}
}

func TestS16_3_Media_AProviderThatCannotMakeATypeIsRefusedWhenTheConfigIsRead(t *testing.T) {
	for _, provider := range []string{"openrouter", "codex-cli", "agy-cli"} {
		e := newEnv(t)
		e.profile("v", "{does: video, provider: "+provider+", model: m}")
		e.useDefault("video", "v")
		r, o := e.ask("", "x", "-o", "a.mp4")
		if o.code != ExitConfig || !strings.Contains(r.Error, `provider "`+provider+`" is not available for does: video`) {
			t.Fatalf("%s: %+v", provider, r)
		}
	}
	// and the ones that make images are not refused for it
	for _, provider := range []string{"openrouter", "codex-cli", "agy-cli", "openai", "fal", "a2e", "grok-cli"} {
		e := newEnv(t)
		e.profile("i", "{does: image, provider: "+provider+", model: m}")
		m, o := e.cmd("profile", "show", "i")
		if pr, _ := m["profile"].(map[string]any); o.code != ExitOK || pr["provider"] != provider {
			t.Fatalf("%s: %+v %v", provider, o, m)
		}
	}
}

func TestS16_3_Media_ACliProviderNeedsNoKeyAndItsBinaryIsWhatDoctorLooksFor(t *testing.T) {
	e := newEnv(t)
	t.Setenv("PATH", t.TempDir()) // none of the tools is installed
	e.profile("g", "{does: image, provider: grok-cli}")
	e.useDefault("image", "g")
	m, o := e.cmd("doctor")
	if o.code != ExitConfig || m["healthy"] != false {
		t.Fatalf("%+v %v", o, m)
	}
	checks, _ := m["checks"].([]any)
	c, _ := checks[0].(map[string]any)
	problems, _ := c["problems"].([]any)
	if len(problems) != 1 || !strings.Contains(problems[0].(string), "grok") {
		t.Fatalf("%v", c)
	}
}

// a2e style: the real OpenAI client against a server that plays the part of the API, to see what
// goes over the wire and what comes of the reply
func TestS3_Media_TheRealOpenAIClientIsCalledWithTheKeyThePromptAndTheModelAndItsReplyBecomesTheFile(t *testing.T) {
	var (
		mu   sync.Mutex
		hits []map[string]any
		path string
		auth string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		var in map[string]any
		_ = json.Unmarshal(body, &in)
		mu.Lock()
		hits, path, auth = append(hits, in), req.Method+" "+req.URL.Path, req.Header.Get("Authorization")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"data":  []map[string]any{{"b64_json": base64.StdEncoding.EncodeToString(testkit.TinyPNG)}},
			"usage": map[string]any{"input_tokens": 12, "output_tokens": 1056},
		})
	}))
	t.Cleanup(srv.Close)

	const key = "sk-test-openai-4b1f77"
	e := newEnv(t)
	e.vars["OPENAI_API_KEY"] = key
	e.profile("oi", "{does: image, provider: openai, url: '"+srv.URL+"/v1', model: gpt-image-x, price: {unit: 0.04}}")
	e.useDefault("image", "oi")
	r, o := e.ask("", "a red fox", "-o", "fox.png")
	if o.code != ExitOK {
		t.Fatalf("%+v", r)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(hits) != 1 || path != "POST /v1/images/generations" || auth != "Bearer "+key {
		t.Fatalf("%d requests; %s; authorization %q", len(hits), path, auth)
	}
	if hits[0]["model"] != "gpt-image-x" || hits[0]["prompt"] != "a red fox" {
		t.Fatalf("%v", hits[0])
	}
	if got := e.readFile("fox.png"); got != string(testkit.TinyPNG) {
		t.Fatalf("%d bytes", len(got))
	}
	// the provider counted what it used, and askx uses that and not an estimate
	if r.Usage.In != 12 || r.Usage.Out != 1056 || r.Usage.Total != 1068 || r.Usage.Estimated || r.Turns != 1 {
		t.Fatalf("%+v", r.Usage)
	}
	if r.USD != 0.04 || r.USDSource != SourceProfile {
		t.Fatalf("usd %v from %s", r.USD, r.USDSource)
	}
	// the key is nowhere askx wrote: not in what it printed, not in the audit record, not in the home
	noSecretAnywhere(t, e.home, key, o)
}

// noSecretAnywhere fails when the secret was printed or is in any file under the home.
func noSecretAnywhere(t *testing.T, home, secret string, o ran) {
	t.Helper()
	if strings.Contains(o.stdout+o.stderr, secret) {
		t.Fatal("the key was printed")
	}
	filepath.Walk(home, func(p string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			if b, _ := os.ReadFile(p); strings.Contains(string(b), secret) {
				t.Errorf("the key is in %s", p)
			}
		}
		return nil
	})
}

func TestS3_Media_ARealClientThatIsRefusedFailsTheCallWithItsStatusAndNeverTheKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		http.Error(w, `{"error":{"message":"billing hard limit reached"}}`, http.StatusPaymentRequired)
	}))
	t.Cleanup(srv.Close)
	const key = "sk-test-openai-92ce10"
	e := newEnv(t)
	e.vars["OPENAI_API_KEY"] = key
	e.profile("oi", "{does: image, provider: openai, url: '"+srv.URL+"/v1', model: gpt-image-x, price: {unit: 0.04}}")
	e.useDefault("image", "oi")
	r, o := e.ask("", "a red fox", "-o", "fox.png")
	if o.code != ExitError || r.Status != StatusError {
		t.Fatalf("%+v", r)
	}
	if strings.Contains(r.Error, key) {
		t.Fatalf("the key is in the error: %q", r.Error)
	}
	noSecretAnywhere(t, e.home, key, o)
	if r.Turns != 0 || r.Usage.Total != 0 || r.USD != 0 {
		t.Fatalf("nothing is counted for a generation that was refused: %+v", r)
	}
	if _, err := os.Stat(e.path("fox.png")); err == nil {
		t.Fatal("a file was written")
	}
}
