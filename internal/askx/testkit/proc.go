package testkit

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"testing"
)

const (
	// roleEnv names the helper role a re-executed test binary must play.
	roleEnv = "ASKX_TESTKIT_ROLE"
	// scriptEnv carries the role's script as JSON.
	scriptEnv = "ASKX_TESTKIT_SCRIPT"
)

// Main is the body of a TestMain function. When the test binary was started as
// a kit helper (see Proc) it plays that role and returns its exit code; in
// every other case it runs the tests.
func Main(m *testing.M) int {
	if role := os.Getenv(roleEnv); role != "" {
		return runRole(role, os.Stdin, os.Stdout, os.Stderr, os.Args[1:])
	}
	return m.Run()
}

func runRole(role string, in io.Reader, out, errw io.Writer, args []string) int {
	raw := os.Getenv(scriptEnv)
	switch role {
	case "acp":
		var s ACPScript
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			fmt.Fprintf(errw, "testkit: bad acp script: %v\n", err)
			return 2
		}
		ServeACP(in, out, s.Config())
		return 0
	case "cli":
		var s CLIScript
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			fmt.Fprintf(errw, "testkit: bad cli script: %v\n", err)
			return 2
		}
		return ServeCLI(in, out, errw, args, s.Config())
	case "streamcli":
		var s StreamCLIScript
		if err := json.Unmarshal([]byte(raw), &s); err != nil {
			fmt.Fprintf(errw, "testkit: bad streamcli script: %v\n", err)
			return 2
		}
		return ServeStreamCLI(in, out, s)
	}
	fmt.Fprintf(errw, "testkit: unknown helper role %q\n", role)
	return 2
}

// Proc is a command line that starts a kit helper: the test binary, with the
// environment that makes it play a role. Put Command and Args in a profile (or
// an ACPOptions), and Env in its env.
type Proc struct {
	Command string
	Args    []string
	Env     map[string]string
}

// EnvList returns Env as KEY=VALUE strings in a stable order.
func (p Proc) EnvList() []string {
	keys := make([]string, 0, len(p.Env))
	for k := range p.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+p.Env[k])
	}
	return out
}

// self builds the Proc that re-executes the running test binary as role.
func self(t testing.TB, role string, script any) Proc {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("testkit: cannot find the test binary: %v", err)
	}
	raw, err := json.Marshal(script)
	if err != nil {
		t.Fatalf("testkit: cannot encode the %s script: %v", role, err)
	}
	return Proc{Command: exe, Env: map[string]string{roleEnv: role, scriptEnv: string(raw)}}
}
