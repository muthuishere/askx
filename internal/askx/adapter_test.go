package askx

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestHelperACP acts as a minimal JSON-RPC 2.0 ACP agent subprocess when
// ASKX_FAKE_ACP=1. It implements initialize, session/new, session/set_mode,
// session/set_config_option, and session/prompt.
func TestHelperACP(t *testing.T) {
	if os.Getenv("ASKX_FAKE_ACP") != "1" {
		return
	}
	mode := os.Getenv("ASKX_FAKE_ACP_SCENARIO")
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(os.Stdout)
	promptTurn := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		switch req.Method {
		case "initialize":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion":   1,
					"agentCapabilities": map[string]any{},
				},
			})
		case "session/new":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"sessionId": "fake-sess-1"},
			})
		case "session/set_mode", "session/set_config_option", "session/set_model":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{},
			})
		case "session/prompt":
			promptTurn++
			var p struct {
				Prompt []struct {
					Text string `json:"text"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(req.Params, &p)
			joined := ""
			for _, b := range p.Prompt {
				joined += b.Text
			}
			var text string
			switch mode {
			case "tool-read":
				if promptTurn == 1 {
					text = `<openai_response>{"role":"assistant","content":null,"tool_calls":[{"type":"function","function":{"name":"read","arguments":{"path":"hello.txt"}}}]}</openai_response>`
				} else if strings.Contains(joined, "ACP-SKILL-MARKER") && strings.Contains(joined, "hello-from-file") {
					text = `<openai_response>{"role":"assistant","content":"acp saw file and skill"}</openai_response>`
				} else {
					text = `<openai_response>{"role":"assistant","content":"missing context"}</openai_response>`
				}
			case "deny-bash":
				text = `<openai_response>{"role":"assistant","content":null,"tool_calls":[{"type":"function","function":{"name":"bash","arguments":{"command":"sudo rm -rf /"}}}]}</openai_response>`
			default:
				if strings.Contains(joined, "<openai_request") {
					text = `<openai_response>{"role":"assistant","content":"hello from fake acp"}</openai_response>`
				} else {
					text = "hello from fake acp"
				}
			}
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": "fake-sess-1",
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": text},
					},
				},
			})
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"stopReason": "end_turn"},
			})
		}
	}
	os.Exit(0)
}

// TestHelperCLI acts as a one-shot custom CLI adapter subprocess when
// ASKX_FAKE_CLI=1.
func TestHelperCLI(t *testing.T) {
	if os.Getenv("ASKX_FAKE_CLI") != "1" {
		return
	}
	scenario := os.Getenv("ASKX_FAKE_CLI_SCENARIO")
	var prompt string
	if pfile := os.Getenv("ASKX_FAKE_CLI_FILE_ARG"); pfile != "" {
		// find the arg after --prompt-file
		for i, a := range os.Args {
			if a == "--prompt-file" && i+1 < len(os.Args) {
				b, _ := os.ReadFile(os.Args[i+1])
				prompt = string(b)
				break
			}
		}
	} else {
		b, _ := io.ReadAll(os.Stdin)
		prompt = string(b)
	}

	switch scenario {
	case "repair":
		if !strings.Contains(prompt, "<previous_attempt_rejected>") {
			// Emit malformed content (object instead of string) to trigger repair
			fmt.Println(`<openai_response>{"role":"assistant","content":{"bad":"object"}}</openai_response>`)
		} else {
			fmt.Println(`<openai_response>{"role":"assistant","content":"repaired ok"}</openai_response>`)
		}
	case "tool-read":
		if !strings.Contains(prompt, "cli-file-content") {
			fmt.Println(`<openai_response>{"role":"assistant","content":null,"tool_calls":[{"type":"function","function":{"name":"read","arguments":{"path":"note.txt"}}}]}</openai_response>`)
		} else {
			fmt.Println(`<openai_response>{"role":"assistant","content":"cli read succeeded"}</openai_response>`)
		}
	case "file-arg":
		if strings.Contains(prompt, "<openai_request") {
			fmt.Println(`<openai_response>{"role":"assistant","content":"prompt file received"}</openai_response>`)
		} else {
			fmt.Println("bad prompt")
		}
	default:
		fmt.Println(`<openai_response>{"role":"assistant","content":"hello from fake cli"}</openai_response>`)
	}
	os.Exit(0)
}

func runRaw(homeDir string, extraEnv map[string]string, args ...string) (stdout, stderr string, code int) {
	var out, errBuf bytes.Buffer
	code = Main(args, IO{
		Stdin:  strings.NewReader(""),
		Stdout: &out,
		Stderr: &errBuf,
		Env: func(k string) string {
			if k == "ASKX_HOME" {
				return homeDir
			}
			if v, ok := extraEnv[k]; ok {
				return v
			}
			return os.Getenv(k)
		},
	})
	return out.String(), errBuf.String(), code
}

func TestACPProfileAnswerToolsSkillsAndPolicy(t *testing.T) {
	homeDir := t.TempDir()
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "hello.txt"), []byte("hello-from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	skillsDir := filepath.Join(t.TempDir(), "skills")
	skillOne := filepath.Join(skillsDir, "demo-skill")
	if err := os.MkdirAll(skillOne, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillOne, "SKILL.md"), []byte("---\nname: demo-skill\ndescription: ACP-SKILL-MARKER test skill\n---\nbody\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	yamlCfg := fmt.Sprintf(`default_profile: acp-basic
profiles:
  acp-basic:
    kind: acp
    command: %q
    args: ["-test.run=^TestHelperACP$"]
    model: mock-acp
    permissionMode: bypass
    skills_dirs: [%q]
    env:
      ASKX_FAKE_ACP: "1"
  acp-tool:
    kind: acp
    command: %q
    args: ["-test.run=^TestHelperACP$"]
    skills_dirs: [%q]
    env:
      ASKX_FAKE_ACP: "1"
      ASKX_FAKE_ACP_SCENARIO: "tool-read"
  acp-deny:
    kind: acp
    command: %q
    args: ["-test.run=^TestHelperACP$"]
    env:
      ASKX_FAKE_ACP: "1"
      ASKX_FAKE_ACP_SCENARIO: "deny-bash"
`, exe, skillsDir, exe, skillsDir, exe)
	if err := os.WriteFile(filepath.Join(homeDir, "profiles.yaml"), []byte(yamlCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Plain text default output via ACP
	stdout, stderr, code := runRaw(homeDir, nil, "--workdir", workDir, "hi")
	if code != ExitOK || strings.TrimSpace(stdout) != "hello from fake acp" {
		t.Fatalf("acp basic: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	// 2. ACP + host Toolkit read tool + skill catalog + --full JSON output
	stdout, stderr, code = runRaw(homeDir, nil, "-p", "acp-tool", "--workdir", workDir, "--full", "read hello.txt")
	if code != ExitOK {
		t.Fatalf("acp tool: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	var full map[string]any
	if err := json.Unmarshal([]byte(stdout), &full); err != nil {
		t.Fatalf("unmarshal --full: %v (%s)", err, stdout)
	}
	if full["answer"] != "acp saw file and skill" {
		t.Fatalf("expected acp saw file and skill, got %#v", full)
	}
	if calls, _ := full["tool_calls"].([]any); len(calls) != 1 {
		t.Fatalf("expected 1 tool call, got %#v", full["tool_calls"])
	}

	// 3. Policy denial still stops ACP runs with exit 6
	stdout, stderr, code = runRaw(homeDir, nil, "-p", "acp-deny", "--workdir", workDir, "--json", "run sudo")
	if code != ExitDenied {
		t.Fatalf("acp deny: expected exit %d, got %d stdout=%q stderr=%q", ExitDenied, code, stdout, stderr)
	}
}

func TestCustomCLIAdapterStdinFileRepairAndTools(t *testing.T) {
	homeDir := t.TempDir()
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "note.txt"), []byte("cli-file-content\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	yamlCfg := fmt.Sprintf(`default_profile: cli-basic
profiles:
  cli-basic:
    style: cli
    command: %q
    args: ["-test.run=^TestHelperCLI$"]
    env:
      ASKX_FAKE_CLI: "1"
  cli-repair:
    style: cli
    command: %q
    args: ["-test.run=^TestHelperCLI$"]
    repairs: 2
    env:
      ASKX_FAKE_CLI: "1"
      ASKX_FAKE_CLI_SCENARIO: "repair"
  cli-tool:
    style: cli
    command: %q
    args: ["-test.run=^TestHelperCLI$"]
    env:
      ASKX_FAKE_CLI: "1"
      ASKX_FAKE_CLI_SCENARIO: "tool-read"
  cli-file:
    style: cli
    command: %q
    args: ["-test.run=^TestHelperCLI$", "--", "--prompt-file", "{{file}}"]
    env:
      ASKX_FAKE_CLI: "1"
      ASKX_FAKE_CLI_SCENARIO: "file-arg"
      ASKX_FAKE_CLI_FILE_ARG: "1"
`, exe, exe, exe, exe)
	if err := os.WriteFile(filepath.Join(homeDir, "profiles.yaml"), []byte(yamlCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Stdin mode
	stdout, stderr, code := runRaw(homeDir, nil, "--workdir", workDir, "hello")
	if code != ExitOK || strings.TrimSpace(stdout) != "hello from fake cli" {
		t.Fatalf("cli basic: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	// 2. Repair loop recovers from structured content drift
	stdout, stderr, code = runRaw(homeDir, nil, "-p", "cli-repair", "--workdir", workDir, "hello")
	if code != ExitOK || strings.TrimSpace(stdout) != "repaired ok" {
		t.Fatalf("cli repair: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	// 3. Multi-turn host tool execution via custom CLI adapter
	stdout, stderr, code = runRaw(homeDir, nil, "-p", "cli-tool", "--workdir", workDir, "--full", "read note.txt")
	if code != ExitOK {
		t.Fatalf("cli tool: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	var full map[string]any
	if err := json.Unmarshal([]byte(stdout), &full); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if full["answer"] != "cli read succeeded" {
		t.Fatalf("expected cli read succeeded, got %#v", full)
	}

	// 4. {{file}} prompt-file placeholder mode
	stdout, stderr, code = runRaw(homeDir, nil, "-p", "cli-file", "--workdir", workDir, "hello")
	if code != ExitOK || strings.TrimSpace(stdout) != "prompt file received" {
		t.Fatalf("cli file: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestProfileCLIAdapterFlagsAndValidation(t *testing.T) {
	homeDir := t.TempDir()
	// Create an ACP preset profile with env redaction
	stdout, stderr, code := runRaw(homeDir, nil,
		"profile", "create", "acp-preset-test",
		"--style", "acp",
		"--preset", "devin",
		"--model", "sonnet",
		"--mode", "bypass",
		"--env", "MY_API_TOKEN=supersecret",
		"--env", "PLAIN_VAR=visible",
	)
	if code != ExitOK {
		t.Fatalf("profile create acp: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if strings.Contains(stdout, "supersecret") {
		t.Fatalf("secret env leaked in create output: %s", stdout)
	}
	if !strings.Contains(stdout, "[set, hidden]") || !strings.Contains(stdout, "visible") {
		t.Fatalf("expected redacted token and visible plain env: %s", stdout)
	}

	// profile list shows acp:devin as target
	stdout, _, code = runRaw(homeDir, nil, "profile", "list")
	if code != ExitOK || !strings.Contains(stdout, "acp:devin") {
		t.Fatalf("profile list missing acp:devin: code=%d stdout=%q", code, stdout)
	}

	// Invalid ACP profile (no preset and no command) fails with ExitConfig
	_, _, code = runRaw(homeDir, nil, "profile", "create", "bad-acp", "--style", "acp")
	if code != ExitOK {
		t.Fatalf("expected create to succeed before ask validation, got %d", code)
	}
	_, stderr, code = runRaw(homeDir, nil, "-p", "bad-acp", "hello")
	if code != ExitConfig || !strings.Contains(stderr, "needs --preset") {
		t.Fatalf("expected ExitConfig for bad-acp, got code=%d stderr=%q", code, stderr)
	}
}
