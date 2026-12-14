package askx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultOllamaURL = "http://127.0.0.1:11434/v1"
	defaultLocalURL  = "http://127.0.0.1:8080/v1"
)

// firstRunDeps is replaced in tests, so they never look at the real machine.
var firstRunDeps = defaultInitDeps

// candidate is an AI found on this machine.
type candidate struct {
	name    string
	profile *Profile
}

// statusCommands are the agent CLIs whose own status command exits non-zero when signed out.
// (devin auth status exits 0 either way, so it is not here.)
var statusCommands = []struct {
	profile string
	argv    []string
}{
	{"claude-cli", []string{"claude", "auth", "status"}},
	{"codex-cli", []string{"codex", "login", "status"}},
}

// cliSignedIn asks an agent CLI whether it is signed in; known is false when it cannot tell.
func cliSignedIn(ctx context.Context, profile string) (ok, known bool) {
	for _, s := range statusCommands {
		if s.profile == profile {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			return exec.CommandContext(ctx, s.argv[0], s.argv[1:]...).Run() == nil, true
		}
	}
	return false, false
}

// pickDefault chooses the profile plain askx uses and says why: a local model server, then a
// signed-in CLI, then an API key, then a CLI whose sign-in askx cannot check. It returns "" when
// the only ones found are signed out.
func pickDefault(ctx context.Context, found []candidate, deps initDeps) (name, why string) {
	has := map[string]bool{}
	for _, c := range found {
		has[c.name] = true
	}
	for _, n := range []string{"ollama", "local"} {
		if has[n] {
			return n, "a model server running on this machine"
		}
	}
	signedOut := map[string]bool{}
	for _, s := range statusCommands {
		if !has[s.profile] || deps.signedIn == nil {
			continue
		}
		if ok, known := deps.signedIn(ctx, s.profile); ok {
			return s.profile, "you are signed in to it"
		} else if known {
			signedOut[s.argv[0]] = true
		}
	}
	for _, n := range []string{"anthropic", "openai"} {
		if has[n] {
			return n, "its API key is set"
		}
	}
	const unchecked = "installed; askx cannot check that you are signed in"
	if has["devin-cli-grpc"] { // falls back to devin-cli-acp by itself
		return "devin-cli-grpc", unchecked
	}
	for _, c := range found {
		if c.profile == nil || !signedOut[c.profile.Preset] {
			return c.name, unchecked
		}
	}
	return "", ""
}

func hasConfig(h string) bool {
	for _, f := range []string{"profiles.yaml", "config.json"} {
		if _, err := os.Stat(filepath.Join(h, f)); !errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

// pickedConnection is non-empty when the caller described the AI to use without a profile.
func (f askFlags) pickedConnection(env func(string) string) string {
	return firstNonEmpty(f.baseURL, f.style, f.model, f.keyEnv, env("ASKX_BASE_URL"), env("ASKX_MODEL"))
}

// firstRun writes the first config from what is on this machine, so plain askx "..." works
// without any setup. It writes nothing when it finds no AI to use.
func firstRun(h string, lookup func(string) string, o IO) (*Config, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	deps := firstRunDeps()
	found := discover(ctx, lookup, deps, defaultOllamaURL, defaultLocalURL)
	name, why := pickDefault(ctx, found, deps)
	if name == "" {
		if len(found) > 0 {
			return nil, fmt.Errorf("first run: %s is installed but signed out; sign in to it and ask again", found[0].name)
		}
		return nil, errors.New("first run: found no AI to use. Install and sign in to an agent CLI (claude, codex, devin, ...), " +
			"start a local model server such as Ollama, or set ANTHROPIC_API_KEY or OPENAI_API_KEY; then ask again")
	}
	cfg := &Config{DefaultProfile: name, Profiles: map[string]*Profile{}}
	for _, c := range found {
		cfg.Profiles[c.name] = c.profile
	}
	if err := saveConfig(h, cfg); err != nil {
		return nil, err
	}
	// Printed even with -q: askx chose an AI and wrote a config, so the caller must hear about it.
	fmt.Fprintf(o.Stderr, "askx: first run: using %s (%s). Change it: askx profile list, askx profile use NAME\n", name, why)
	return cfg, nil
}

// readyHint names a configured profile that is signed in, for the error about a profile that is not usable.
func readyHint(cfg *Config, failing string) string {
	signedIn := firstRunDeps().signedIn
	if signedIn == nil {
		return ""
	}
	for _, s := range statusCommands {
		if s.profile == failing || cfg.Profiles[s.profile] == nil {
			continue
		}
		if ok, _ := signedIn(context.Background(), s.profile); ok {
			return fmt.Sprintf("; or switch to one that is ready: askx profile use %s", s.profile)
		}
	}
	return ""
}

// firstChatModel skips embedding models, which cannot answer.
func firstChatModel(models []string) string {
	for _, m := range models {
		if !strings.Contains(strings.ToLower(m), "embed") {
			return m
		}
	}
	return ""
}
