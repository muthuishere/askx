package testkit_test

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	tn "github.com/muthuishere/toolnexus/golang"
	"github.com/muthuishere/toolnexus/golang/harness/freehand"
)

// Layer 1 for composition (docs/SPEC-NEXT.md section 7 and 16.5): what ToolNexus gives a
// command run by its bash tool. askx hands a child askx the run it belongs to through the
// environment, and these tests pin the three facts that design stands on, so a ToolNexus
// upgrade that changes one fails here and not in a run.

func needPOSIXShell(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell contract")
	}
	if _, err := exec.LookPath("env"); err != nil {
		t.Skip("no env utility")
	}
}

// runBash runs one command through the bash tool of a fresh toolkit built with shell.
func runBash(t *testing.T, shell []string, command string) string {
	t.Helper()
	tk, err := tn.CreateToolkit(context.Background(), tn.Options{
		Builtins: tn.BuiltinsConfig{BaseDir: t.TempDir(), Shell: shell},
	})
	if err != nil {
		t.Fatalf("CreateToolkit: %v", err)
	}
	defer tk.Close()
	res, err := tk.Execute(context.Background(), "bash", map[string]any{"command": command})
	if err != nil {
		t.Fatalf("bash: %v", err)
	}
	return strings.TrimSpace(res.Output)
}

// TestContract_Bash_InheritsTheProcessEnvironment: a command sees the environment of the host
// process, because the tool never sets one of its own. This is how an unmodified toolkit would
// hand a child askx whatever the host process holds, and why askx must not rely on it.
func TestContract_Bash_InheritsTheProcessEnvironment(t *testing.T) {
	needPOSIXShell(t)
	t.Setenv("ASKX_CONTRACT_VAR", "from-the-process")
	if got := runBash(t, nil, `printf %s "$ASKX_CONTRACT_VAR"`); got != "from-the-process" {
		t.Fatalf("bash saw %q", got)
	}
}

// TestContract_Bash_ShellPrefixSetsTheEnvironmentOfOneToolkit: BuiltinsConfig.Shell is used
// verbatim as the argv prefix, so `env NAME=value sh -c` gives every command of that toolkit
// the variables, wins over a variable of the same name in the process, and changes nothing in
// the process or in another toolkit. This is the per-call environment askx hands to children.
func TestContract_Bash_ShellPrefixSetsTheEnvironmentOfOneToolkit(t *testing.T) {
	needPOSIXShell(t)
	t.Setenv("ASKX_CONTRACT_VAR", "old")
	envBin, _ := exec.LookPath("env")
	one := []string{envBin, "ASKX_CONTRACT_VAR=one", "ASKX_CONTRACT_OTHER=a b=c", "/bin/sh", "-c"}
	two := []string{envBin, "ASKX_CONTRACT_VAR=two", "/bin/sh", "-c"}

	const show = `printf '%s|%s' "$ASKX_CONTRACT_VAR" "$ASKX_CONTRACT_OTHER"`
	if got := runBash(t, one, show); got != "one|a b=c" {
		t.Errorf("first toolkit saw %q", got)
	}
	if got := runBash(t, two, show); got != "two|" {
		t.Errorf("second toolkit saw %q", got)
	}
	if got := os.Getenv("ASKX_CONTRACT_VAR"); got != "old" {
		t.Errorf("the host process environment changed to %q", got)
	}
}

// TestContract_Bash_PrefixKeepsTheCommandAsOneArgument: the command is the last argument of
// the prefix, whatever it holds, so quoting, pipes and `$1` mean what they do under plain
// `sh -c`.
func TestContract_Bash_PrefixKeepsTheCommandAsOneArgument(t *testing.T) {
	needPOSIXShell(t)
	envBin, _ := exec.LookPath("env")
	shell := []string{envBin, "ASKX_CONTRACT_VAR=x", "/bin/sh", "-c"}
	got := runBash(t, shell, `echo "a b" | tr a-z A-Z; echo "[$1][$0]"; exit 3`)
	if !strings.HasPrefix(got, "A B\n[]") {
		t.Fatalf("got %q", got)
	}
}

// TestContract_Bash_RunsWithTheNullDeviceAsStdin: a command gets /dev/null on stdin, never the
// host's stdin. A child askx started this way finds no piped input and does not wait for any.
func TestContract_Bash_RunsWithTheNullDeviceAsStdin(t *testing.T) {
	needPOSIXShell(t)
	got := runBash(t, nil, `if [ -p /dev/stdin ]; then echo pipe; else echo "not a pipe"; fi; if [ -t 0 ]; then echo tty; fi; cat | wc -c`)
	lines := strings.Fields(strings.ReplaceAll(got, "not a pipe", "notapipe"))
	if len(lines) != 2 || lines[0] != "notapipe" || lines[1] != "0" {
		t.Fatalf("stdin is not the null device: %q", got)
	}
}

// TestContract_Freehand_ShellPrefixSetsTheEnvironment: the freehand harness replaces the bash
// tool with its own, which runs Options.Shell the same way, so the same prefix works there.
func TestContract_Freehand_ShellPrefixSetsTheEnvironment(t *testing.T) {
	needPOSIXShell(t)
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	envBin, _ := exec.LookPath("env")
	tools := freehand.Tools(freehand.Options{
		Dir:   t.TempDir(),
		Shell: []string{envBin, "ASKX_CONTRACT_VAR=freehand", "bash", "-lc"},
	}, freehand.NewHistory(4, nil))
	var bash *tn.Tool
	for i := range tools {
		if tools[i].Name == "bash" {
			bash = &tools[i]
		}
	}
	if bash == nil {
		t.Fatal("no bash tool")
	}
	res, err := bash.Execute(map[string]any{"command": `printf %s "$ASKX_CONTRACT_VAR"`}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(res.Output) != "freehand" {
		t.Fatalf("freehand bash saw %q", res.Output)
	}
}
