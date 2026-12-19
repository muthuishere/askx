package testkit

import (
	"io"
	"os"
	"strings"
	"testing"
)

// CLIReply is what the mock CLI does for one invocation.
type CLIReply struct {
	// Stdout is printed verbatim: add the newline yourself.
	Stdout string `json:"stdout,omitempty"`
	Stderr string `json:"stderr,omitempty"`
	Exit   int    `json:"exit,omitempty"`
}

// CLIScript scripts a mock command-line tool: a process that reads a prompt
// and prints a scripted answer.
type CLIScript struct {
	// Runs answers the successive invocations; the last repeats. The count
	// comes from the number of lines already in Log, so without a Log every
	// invocation is the first.
	Runs []CLIReply `json:"runs"`
	// Log is an NDJSON file the tool appends one line per invocation to:
	// {"n":1,"prompt":...,"args":[...],"env":{...}}. Read it with ReadLog.
	Log string `json:"log,omitempty"`
	// Env names environment variables to record in the log, to prove what a
	// child process inherited (for example ASKX_RUN_ID).
	Env []string `json:"env,omitempty"`
	// PromptFile is the flag (for example --prompt-file) after which the tool
	// finds a file holding the prompt. Empty: the prompt is on stdin.
	PromptFile string `json:"prompt_file,omitempty"`
}

// Proc is the command line that starts this tool.
func (s CLIScript) Proc(t testing.TB) Proc { return self(t, "cli", s) }

// Config turns the script into the engine's configuration.
func (s CLIScript) Config() CLIConfig {
	return CLIConfig{Log: s.Log, Env: s.Env, PromptFile: s.PromptFile, Reply: func(n int, _ string) CLIReply {
		if len(s.Runs) == 0 {
			return CLIReply{}
		}
		i := n - 1
		if i >= len(s.Runs) {
			i = len(s.Runs) - 1
		}
		return s.Runs[i]
	}}
}

// CLIConfig drives ServeCLI. Reply may look at the prompt text, which a JSON
// script cannot; use it from a helper that runs inside the child process.
type CLIConfig struct {
	Reply      func(n int, prompt string) CLIReply
	Log        string
	Env        []string
	PromptFile string
}

// ServeCLI plays one invocation of a command-line tool and returns its exit
// code. args are the tool's arguments without the program name.
func ServeCLI(in io.Reader, out, errw io.Writer, args []string, cfg CLIConfig) int {
	n := 1
	if raw, err := os.ReadFile(cfg.Log); err == nil {
		n += strings.Count(string(raw), "\n")
	}
	var prompt string
	if cfg.PromptFile != "" {
		for i, a := range args {
			if a == cfg.PromptFile && i+1 < len(args) {
				b, _ := os.ReadFile(args[i+1])
				prompt = string(b)
				break
			}
		}
	} else {
		b, _ := io.ReadAll(in)
		prompt = string(b)
	}
	env := map[string]string{}
	for _, k := range cfg.Env {
		env[k] = os.Getenv(k)
	}
	appendLine(cfg.Log, map[string]any{"n": n, "prompt": prompt, "args": args, "env": env})
	r := cfg.Reply(n, prompt)
	_, _ = io.WriteString(out, r.Stdout)
	_, _ = io.WriteString(errw, r.Stderr)
	return r.Exit
}
