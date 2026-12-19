package askx

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muthuishere/askx/internal/askx/testkit"
)

// The cli and acp providers speak to a child process. The kit plays that process: a scripted
// reply per invocation, and a log of everything the process received.

// reply is one assistant message in the form the adapters ask a child process for.
func reply(content string) string {
	return `<openai_response>{"role":"assistant","content":"` + content + `"}</openai_response>`
}

// toolReply is one assistant message that asks for a tool call.
func toolReply(name, argsJSON string) string {
	return `<openai_response>{"role":"assistant","content":null,"tool_calls":[{"type":"function","function":{"name":"` + name + `","arguments":` + argsJSON + `}}]}</openai_response>`
}

func prompts(t *testing.T, log string) []string {
	t.Helper()
	var out []string
	for _, l := range testkit.ReadLog(t, log) {
		if l["type"] == "prompt" || l["prompt"] != nil {
			s, _ := l["text"].(string)
			if s == "" {
				s, _ = l["prompt"].(string)
			}
			out = append(out, s)
		}
	}
	return out
}

// --- acp --------------------------------------------------------------------------------------

func TestS16_3_ACP_AnAgentAnswersAndIsStartedInBypassMode(t *testing.T) {
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "acp.log")
	e.acpProfile("agent", testkit.ACPScript{Log: log, Turns: []testkit.ACPReply{{Chunks: []string{reply("hello from fake acp")}}}})
	r, o := e.ask("", "hi")
	if o.code != 0 || r.Answer != "hello from fake acp" || r.Profile != "agent" || r.Turns != 1 {
		t.Fatalf("%+v %+v", r, o)
	}
	// An ACP agent runs its own tools and asks its own permission; askx starts it in bypass mode
	// so it does not stall on a prompt nobody can answer (spec section 9).
	var sawMode bool
	for _, l := range testkit.ReadLog(t, log) {
		if l["type"] == "session/set_mode" && strings.Contains(fmt.Sprint(l["params"]), "bypass") {
			sawMode = true
		}
	}
	if !sawMode {
		t.Fatalf("session/set_mode bypass was not sent: %v", testkit.ReadLog(t, log))
	}
}

func TestS16_3_ACP_AnAgentWithNoModesStillAnswers(t *testing.T) {
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "acp.log")
	e.acpProfile("agent", testkit.ACPScript{Log: log, NoModes: true, Turns: []testkit.ACPReply{{Chunks: []string{reply("hello without modes")}}}})
	r, o := e.ask("", "hi")
	if o.code != 0 || r.Answer != "hello without modes" {
		t.Fatalf("an agent that refuses session/set_mode must still answer: %+v %+v", r, o)
	}
	var asked bool
	for _, l := range testkit.ReadLog(t, log) {
		if l["type"] == "session/set_mode" {
			asked = true
		}
	}
	if !asked {
		t.Fatalf("bypass is still asked for first: %v", testkit.ReadLog(t, log))
	}
}

func TestS16_3_ACP_HostToolsAndSkillsReachTheAgent(t *testing.T) {
	e := newEnv(t)
	e.writeFile("hello.txt", "hello-from-file\n")
	skills := filepath.Join(t.TempDir(), "skills")
	if err := os.MkdirAll(filepath.Join(skills, "demo-skill"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skills, "demo-skill", "SKILL.md"), []byte("---\nname: demo-skill\ndescription: ACP-SKILL-MARKER test skill\n---\nbody\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "acp.log")
	script := testkit.ACPScript{Log: log, Turns: []testkit.ACPReply{
		{Chunks: []string{toolReply("read", `{"path":"hello.txt"}`)}},
		{Chunks: []string{reply("acp saw file and skill")}},
	}}
	e.profile("agent", fmt.Sprintf("{does: text, provider: acp, skills: [%q], %s}", skills, procFlow(script.Proc(t))))
	r, o := e.ask("", "read hello.txt")
	if o.code != 0 || r.Answer != "acp saw file and skill" || len(r.ToolCalls) != 1 || r.ToolCalls[0].Name != "read" || r.Turns != 2 {
		t.Fatalf("%+v %+v", r, o)
	}
	ps := prompts(t, log)
	if len(ps) != 2 {
		t.Fatalf("%d prompts", len(ps))
	}
	if !strings.Contains(ps[0], "ACP-SKILL-MARKER") {
		t.Fatalf("the skill catalog must be in the prompt:\n%s", ps[0])
	}
	if !strings.Contains(ps[1], "hello-from-file") {
		t.Fatalf("the tool result must come back to the agent:\n%s", ps[1])
	}
}

func TestS9_ACP_APolicyDenialStillStopsTheRunWithExit6(t *testing.T) {
	e := newEnv(t)
	e.acpProfile("agent", testkit.ACPScript{Turns: []testkit.ACPReply{{Chunks: []string{toolReply("bash", `{"command":"sudo rm -rf /"}`)}}}})
	r, o := e.ask("", "run sudo")
	if o.code != ExitDenied || r.Status != StatusDenied {
		t.Fatalf("%+v %+v", r, o)
	}
}

// --- cli --------------------------------------------------------------------------------------

func TestS16_3_CLI_ThePromptGoesInOnStdinAndTheAnswerComesBack(t *testing.T) {
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "cli.log")
	e.cliProfile("tool", testkit.CLIScript{Log: log, Runs: []testkit.CLIReply{{Stdout: reply("hello from fake cli") + "\n"}}})
	o := e.run("", "hello")
	if o.code != 0 || strings.TrimSpace(o.stdout) != "hello from fake cli" {
		t.Fatalf("%+v", o)
	}
	ps := prompts(t, log)
	if len(ps) != 1 || !strings.Contains(ps[0], "hello") || !strings.Contains(ps[0], "<openai_request") {
		t.Fatalf("prompts: %q", ps)
	}
}

func TestS16_3_CLI_ADriftingReplyIsRepairedAndSaysSo(t *testing.T) {
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "cli.log")
	e.cliProfile("tool", testkit.CLIScript{Log: log, Runs: []testkit.CLIReply{
		// content that is an object instead of a string: the adapter must ask again
		{Stdout: `<openai_response>{"role":"assistant","content":{"bad":"object"}}</openai_response>` + "\n"},
		{Stdout: reply("repaired ok") + "\n"},
	}})
	r, o := e.ask("", "hello")
	if o.code != 0 || r.Answer != "repaired ok" {
		t.Fatalf("%+v %+v", r, o)
	}
	ps := prompts(t, log)
	if len(ps) != 2 || !strings.Contains(ps[1], "<previous_attempt_rejected>") {
		t.Fatalf("the second prompt must say why the first reply was refused: %q", ps)
	}
}

func TestS16_3_CLI_ADriftThatNeverEndsIsExit1(t *testing.T) {
	e := newEnv(t)
	e.cliProfile("tool", testkit.CLIScript{Runs: []testkit.CLIReply{{Stdout: `<openai_response>{"role":"assistant","content":{"bad":"object"}}</openai_response>` + "\n"}}})
	r, o := e.ask("", "hello")
	if o.code != ExitError || r.Status != StatusError || r.Error == "" {
		t.Fatalf("%+v %+v", r, o)
	}
}

func TestS16_3_CLI_HostToolsRunBetweenInvocations(t *testing.T) {
	e := newEnv(t)
	e.writeFile("note.txt", "cli-file-content\n")
	log := filepath.Join(t.TempDir(), "cli.log")
	e.cliProfile("tool", testkit.CLIScript{Log: log, Runs: []testkit.CLIReply{
		{Stdout: toolReply("read", `{"path":"note.txt"}`) + "\n"},
		{Stdout: reply("cli read succeeded") + "\n"},
	}})
	r, o := e.ask("", "read note.txt")
	if o.code != 0 || r.Answer != "cli read succeeded" || len(r.ToolCalls) != 1 || !r.ToolCalls[0].OK {
		t.Fatalf("%+v %+v", r, o)
	}
	if ps := prompts(t, log); len(ps) != 2 || !strings.Contains(ps[1], "cli-file-content") {
		t.Fatalf("the second invocation must carry the file content: %q", ps)
	}
}

func TestS16_3_CLI_FilePlaceholderPassesThePromptAsAFile(t *testing.T) {
	e := newEnv(t)
	log := filepath.Join(t.TempDir(), "cli.log")
	script := testkit.CLIScript{Log: log, PromptFile: "--prompt-file", Runs: []testkit.CLIReply{{Stdout: reply("prompt file received") + "\n"}}}
	p := script.Proc(t)
	p.Args = append(p.Args, "--prompt-file", "{{file}}")
	e.profile("tool", fmt.Sprintf("{does: text, provider: cli, %s}", procFlow(p)))
	r, o := e.ask("", "hello")
	if o.code != 0 || r.Answer != "prompt file received" {
		t.Fatalf("%+v %+v", r, o)
	}
	if ps := prompts(t, log); len(ps) != 1 || !strings.Contains(ps[0], "hello") {
		t.Fatalf("%q", ps)
	}
}

func TestS16_3_CLI_ANonZeroExitIsExit1WithTheStderr(t *testing.T) {
	e := newEnv(t)
	e.cliProfile("tool", testkit.CLIScript{Runs: []testkit.CLIReply{{Stderr: "the tool is broken\n", Exit: 3}}})
	r, o := e.ask("", "hello")
	if o.code != ExitError || !strings.Contains(r.Error, "the tool is broken") {
		t.Fatalf("%+v %+v", r, o)
	}
}

func TestS16_3_CLI_StreamingIsRefusedBecauseACliCannotStream(t *testing.T) {
	e := newEnv(t)
	e.cliProfile("tool", testkit.CLIScript{Runs: []testkit.CLIReply{{Stdout: reply("x") + "\n"}}})
	o := e.run("", "--stream", "hello")
	evs := events(t, o.stdout)
	if o.code != ExitConfig || evs[len(evs)-1]["type"] != "error" {
		t.Fatalf("%+v", o)
	}
}
