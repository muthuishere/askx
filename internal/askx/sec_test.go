package askx

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// secHost is a machine with the real askx binary and a stand-in sec, which answers "ls --json" and
// "run NAME[=VAR],... -- CMD" as sec does, and logs how it was called.
type secHost struct {
	*env
	bin, log string
}

func newSecHost(t *testing.T) *secHost {
	needShell(t)
	e := newEnv(t)
	h := &secHost{env: e, bin: t.TempDir(), log: filepath.Join(t.TempDir(), "sec.log")}
	script := `#!/bin/sh
echo "$1 $2" >> '` + h.log + `'
if [ "$1" = ls ]; then
  echo '[{"name":"SEC_TEST_KEY","type":"value"},{"name":"OTHER_KEY","type":"value"},{"name":"SEC_TEST_KEY","project":"shop","env":"production","type":"value"},{"name":"A_FILE","type":"file"}]'
  exit 0
fi
[ "$1" = run ] || exit 2
specs=$2; shift 3
for s in $(echo "$specs" | tr , ' '); do
  name=${s%%=*}; var=${s#*=}; var=${var##*:}
  export "$var=value-of-$(echo "$name" | tr ':@' '--')"
done
exec "$@"
`
	if err := os.WriteFile(filepath.Join(h.bin, "sec"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return h
}

// askx runs the binary with no key in its environment.
func (h *secHost) askx(stdin string, extra []string, args ...string) (stdout, stderr string, code int) {
	h.t.Helper()
	h.write()
	return h.start(h.home, stdin, extra, args...)
}

// askxHome runs the binary with an empty askx home.
func (h *secHost) askxHome(home string, args ...string) (stdout, stderr string, code int) {
	return h.start(home, "", nil, args...)
}

func (h *secHost) start(home, stdin string, extra []string, args ...string) (stdout, stderr string, code int) {
	h.t.Helper()
	cmd := exec.Command(askxBinary(h.t), args...)
	cmd.Env = append([]string{"HOME=" + home, "ASKX_HOME=" + home, "ASKX_NO_HOSTS=1", "PATH=" + h.bin + ":/usr/bin:/bin"}, extra...)
	cmd.Dir = h.work
	var so, se bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(stdin), &so, &se
	if err := cmd.Run(); cmd.ProcessState == nil {
		h.t.Fatal(err)
	}
	return so.String(), se.String(), cmd.ProcessState.ExitCode()
}

func (h *secHost) calls() string {
	b, _ := os.ReadFile(h.log)
	return string(b)
}

func (h *secHost) keyed(name, key string, turns ...testkit.Turn) *testkit.LLM {
	if len(turns) == 0 {
		turns = append(turns, say("unused"))
	}
	return h.mockOpts(name, testkit.OpenAI, "key_env: "+quoted(key), turns...)
}

func quoted(s string) string { return fmt.Sprintf("%q", s) }

func TestSec_ACallFindsItsKeyInSecAndKeepsInputOutputAndExitCode(t *testing.T) {
	h := newSecHost(t)
	llm := h.keyed("m", "SEC_TEST_KEY", say("hello"))
	so, se, code := h.askx("from stdin", nil, "-p", "m", "--tools", "none", "say it")
	if code != 0 || strings.TrimSpace(so) != "hello" {
		t.Fatalf("%d %q %q", code, so, se)
	}
	last := llm.Last()
	if got := last.Header.Get("Authorization"); got != "Bearer value-of-SEC_TEST_KEY" {
		t.Fatalf("key: %q", got)
	}
	if !strings.Contains(fmt.Sprint(last.Body), "from stdin") {
		t.Fatal("the piped input was lost")
	}
	if c := h.calls(); strings.Count(c, "run ") != 1 || !strings.Contains(c, "run SEC_TEST_KEY\n") {
		t.Fatalf("only the key of this call is asked for, once: %q", c)
	}
	if n := len(h.auditRecords()); n != 1 {
		t.Fatalf("one call is one record, got %d", n)
	}
}

func TestSec_TheEnvironmentWinsAndOffMeansOff(t *testing.T) {
	h := newSecHost(t)
	llm := h.keyed("m", "SEC_TEST_KEY", say("a"))
	if so, se, code := h.askx("", []string{"SEC_TEST_KEY=mine"}, "-p", "m", "--tools", "none", "x"); code != 0 {
		t.Fatalf("%d %q %q", code, so, se)
	}
	if got := llm.Last().Header.Get("Authorization"); got != "Bearer mine" || h.calls() != "" {
		t.Fatalf("%q %q", got, h.calls())
	}
	_, se, code := h.askx("", []string{"ASKX_SEC=off"}, "-p", "m", "--tools", "none", "x")
	if code != ExitConfig || !strings.Contains(se, "SEC_TEST_KEY") || h.calls() != "" {
		t.Fatalf("%d %q %q", code, se, h.calls())
	}
}

func TestSec_AKeySecDoesNotHoldIsExit3(t *testing.T) {
	h := newSecHost(t)
	h.keyed("m", "NOT_IN_SEC")
	_, se, code := h.askx("", nil, "-p", "m", "x")
	if code != ExitConfig || !strings.Contains(se, "env var NOT_IN_SEC") || strings.Contains(h.calls(), "run") {
		t.Fatalf("%d %q %q", code, se, h.calls())
	}
}

func TestSec_AnExplicitReferenceNamesAProjectSecret(t *testing.T) {
	h := newSecHost(t)
	llm := h.keyed("m", "sec:shop@production:SEC_TEST_KEY", say("ok"))
	// a variable of the same name is not what the profile asked for
	so, se, code := h.askx("", []string{"SEC_TEST_KEY=mine"}, "-p", "m", "--tools", "none", "x")
	if code != 0 {
		t.Fatalf("%d %q %q", code, so, se)
	}
	if got := llm.Last().Header.Get("Authorization"); got != "Bearer value-of-shop-production-SEC_TEST_KEY" {
		t.Fatalf("%q", got)
	}
	so, _, _ = h.askx("", nil, "profile", "show", "m")
	if !strings.Contains(so, "sec:shop@production:SEC_TEST_KEY") || strings.Contains(so, "ASKX_SEC_") {
		t.Fatalf("the reference is shown as written: %s", so)
	}
}

func TestSec_AFallbackBringsItsKeyAndNothingElse(t *testing.T) {
	h := newSecHost(t)
	h.keyed("b", "OTHER_KEY", say("b"))
	h.mockOpts("a", testkit.OpenAI, "key_env: SEC_TEST_KEY, fallback: [b]", say("a"))
	h.keyed("unused", "NOT_IN_SEC")
	if so, se, code := h.askx("", nil, "-p", "a", "--tools", "none", "x"); code != 0 {
		t.Fatalf("%d %q %q", code, so, se)
	}
	if !strings.Contains(h.calls(), "run SEC_TEST_KEY,OTHER_KEY\n") {
		t.Fatalf("%q", h.calls())
	}
}

func TestSec_DoctorSaysTheKeyIsInSecWithoutAskingForIt(t *testing.T) {
	h := newSecHost(t)
	h.keyed("m", "SEC_TEST_KEY")
	so, se, code := h.askx("", nil, "doctor")
	var m struct{ Checks []doctorCheck }
	if err := json.Unmarshal([]byte(so), &m); err != nil || code != 0 || len(m.Checks) != 1 || m.Checks[0].Key != "sec" {
		t.Fatalf("%d %s %s %v", code, so, se, err)
	}
	if strings.Contains(h.calls(), "run") {
		t.Fatalf("%q", h.calls())
	}
}

func TestSec_KeyEnvTakesANameOrAReferenceAndNeverAKey(t *testing.T) {
	for v, ok := range map[string]bool{
		"OPENAI_API_KEY": true, "sec:OPENAI_API_KEY": true, "sec:shop:KEY": true, "sec:shop@production:KEY": true, "sec:team/app@dev:KEY": true,
		"sec:": false, "sec:a b": false, "sk-1234567890abcdef": false, "sec:x;rm": false, "sec:KEY=OTHER": false, "sec:A,B": false,
	} {
		_, err := parseConfig([]byte("profiles:\n  m: {does: text, provider: anthropic, model: x, key_env: " + quoted(v) + "}\n"))
		if (err == nil) != ok {
			t.Errorf("%q: %v", v, err)
		}
	}
}

// A key fetched for one profile is not handed to the programs askx starts.
func TestSec_AFetchedKeyIsNotGivenToAnAgentCLI(t *testing.T) {
	h := newSecHost(t)
	h.tool("claude", "cat >/dev/null\n"+cliReply("key=[$SEC_TEST_KEY] via=[$ASKX_VIA_SEC]"))
	h.profile("own", "{does: text, provider: claude-cli}")
	h.profile("api", "{does: text, provider: openai, url: http://127.0.0.1:9, model: m, key_env: SEC_TEST_KEY, fallback: [own]}")
	so, se, code := h.askx("", nil, "-p", "api", "--tools", "none", "x")
	if code != 0 || !strings.Contains(so, "key=[] via=[]") || !strings.Contains(h.calls(), "run SEC_TEST_KEY") {
		t.Fatalf("%d %q %q %q", code, so, se, h.calls())
	}
}

// Claude Code is given an attachment through its Read tool, in a directory with nothing else in it.
func TestS14_Attach_ClaudeCLIReadsTheFileInAPrivateDirectory(t *testing.T) {
	h := newSecHost(t)
	h.tool("claude", "n=$(cat | grep '^- askx-img' | tr '\\n' ' ')\nf=$(ls -A | tr '\\n' ' ')\n"+cliReply("$(echo $* | tr '\\n' ' ') $n $f $(pwd)"))
	h.profile("c", "{does: text, provider: claude-cli}")
	h.writeFile("a.png", string(pngHead))
	h.writeFile("b.pdf", "%PDF-1.4\n%%EOF\n")
	so, se, code := h.askx("", nil, "-p", "c", "--tools", "none", "-f", "a.png", "-f", "b.pdf", "x")
	if code != 0 || !strings.Contains(so, "--tools Read ") || !strings.Contains(so, "--permission-mode dontAsk ") || strings.Count(so, "askx-img-") != 4 || !strings.Contains(so, ".pdf") {
		t.Fatalf("%d %q %q", code, so, se)
	}
	lines := strings.Fields(so)
	if dir := lines[len(lines)-1]; !strings.Contains(dir, "askx-media-") {
		t.Fatalf("%q", so)
	} else if _, err := os.Stat(dir); err == nil {
		t.Fatal("the directory is still there")
	}
}

// cliReply prints text as the answer askx expects of a one-shot CLI; the shell expands it.
func cliReply(text string) string {
	return "echo \"<openai_response>{\\\"role\\\":\\\"assistant\\\",\\\"content\\\":\\\"" + text + "\\\"}</openai_response>\""
}

// tool puts a program on the PATH of the host.
func (h *secHost) tool(name, script string) {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(h.bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		h.t.Fatal(err)
	}
}

// init adds what answers a call, and says why it left the others out.
func TestS16_0_Init_TestsWhatItFindsAndAddsWhatAnswers(t *testing.T) {
	h := newSecHost(t)
	h.tool("claude", "cat >/dev/null\n"+cliReply("ok"))
	h.tool("copilot", "echo 'Model is not available' >&2; exit 1")
	run := func(args ...string) (map[string]any, *Config) {
		so, se, code := h.askxHome(h.t.TempDir(), args...)
		var m map[string]any
		if err := json.Unmarshal([]byte(so), &m); err != nil || code != 0 {
			t.Fatalf("%d %q %q", code, so, se)
		}
		cfg, err := loadConfig(filepath.Dir(m["config"].(string)))
		if err != nil {
			t.Fatal(err)
		}
		return m, cfg
	}
	m, cfg := run("init")
	if cfg.Profiles["claude-cli"] == nil || cfg.Profiles["copilot-cli"] != nil || cfg.Defaults.Text != "claude-cli" {
		t.Fatalf("%v %v", cfg.names(), cfg.Defaults)
	}
	if why, _ := m["not_added"].(map[string]any); !strings.Contains(fmt.Sprint(why["copilot-cli"]), "not available") {
		t.Fatalf("%v", m)
	}
	if _, cfg := run("init", "--no-test"); cfg.Profiles["copilot-cli"] == nil {
		t.Fatalf("--no-test adds what is found: %v", cfg.names())
	}
}

func TestS16_0_Doctor_LiveMakesACallWithEachProfile(t *testing.T) {
	h := newSecHost(t)
	h.tool("claude", "cat >/dev/null\n"+cliReply("ok"))
	h.tool("copilot", "echo 'signed out' >&2; exit 1")
	h.profile("good", "{does: text, provider: claude-cli}")
	h.profile("bad", "{does: text, provider: copilot-cli}")
	if so, _, code := h.askx("", nil, "doctor"); code != 0 {
		t.Fatalf("without --live nothing is called: %s", so)
	}
	so, _, code := h.askx("", nil, "doctor", "--live")
	var m struct{ Checks []doctorCheck }
	if err := json.Unmarshal([]byte(so), &m); err != nil || code != ExitConfig || len(m.Checks) != 2 {
		t.Fatalf("%d %s", code, so)
	}
	if bad, good := m.Checks[0], m.Checks[1]; !good.OK || !good.Live.OK || bad.OK || !strings.Contains(bad.Live.Error, "signed out") {
		t.Fatalf("%s", so)
	}
}
