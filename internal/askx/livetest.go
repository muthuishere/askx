package askx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// Live tests. A program on the PATH may be signed out and a key may have no credit, and only a call
// says so. askx init makes one small call to each provider it finds and adds the ones that answer;
// askx doctor --live does the same for the profiles in askx.yaml. Each is askx profile test NAME in
// a process of its own, so keys, fallbacks and time limits are those of any other call.

const liveTimeout = 90 * time.Second

// liveResult is the outcome of one test call.
type liveResult struct {
	OK         bool   `json:"ok"`
	Error      string `json:"error,omitempty"`
	DurationMs int64  `json:"duration_ms"`
}

// testLive runs askx profile test for each name against the config in dir, all at once. env is
// added to the environment.
func testLive(o IO, dir string, names []string, env ...string) map[string]liveResult {
	results := make(map[string]liveResult, len(names))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, name := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), liveTimeout)
			defer cancel()
			start := time.Now()
			cmd := exec.CommandContext(ctx, o.Self, "profile", "test", name)
			cmd.Env = append(append(os.Environ(), env...), "ASKX_HOME="+dir)
			cmd.WaitDelay = 2 * time.Second
			var so bytes.Buffer
			cmd.Stdout = &so
			err := cmd.Run()
			res := liveResult{OK: err == nil, DurationMs: time.Since(start).Milliseconds()}
			if err != nil {
				res.Error = liveError(so.Bytes())
				if ctx.Err() != nil {
					res.Error = fmt.Sprintf("no answer in %s", liveTimeout)
				}
			}
			mu.Lock()
			results[name] = res
			mu.Unlock()
		}()
	}
	wg.Wait()
	return results
}

// liveError is the reason in what askx profile test printed.
func liveError(b []byte) string {
	var body struct {
		Error  string
		Checks doctorCheck
		Live   struct{ Error string }
	}
	_ = json.Unmarshal(b, &body)
	reason := firstNonEmpty(body.Live.Error, body.Error)
	if reason == "" && len(body.Checks.Problems) > 0 {
		reason = body.Checks.Problems[0]
	}
	// what the provider said, without the wrapping of the transport
	reason = liveNoiseRe.ReplaceAllString(reason, "")
	if m := liveMessageRe.FindStringSubmatch(reason); m != nil {
		reason = m[1]
	}
	return firstLine(firstNonEmpty(reason, "the test call failed"), 300)
}

var (
	liveNoiseRe   = regexp.MustCompile(`^Post "[^"]*": (?:cli adapter \([^)]*\): )?(?:exit status \d+: )?`)
	liveMessageRe = regexp.MustCompile(`"message":\s*"((?:[^"\\]|\\.)+)"`)
)

// tryProfiles tests profiles that are not in the config yet, from a scratch home. A fallback is left
// out: it would answer for a profile that does not work.
func tryProfiles(o IO, profiles map[string]*Profile, env []string) (map[string]liveResult, error) {
	dir, err := os.MkdirTemp("", "askx-init-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	alone := map[string]*Profile{}
	var names []string
	for name, p := range profiles {
		cp := *p
		cp.Fallback = nil
		alone[name] = &cp
		names = append(names, name)
	}
	b, err := yaml.Marshal(map[string]any{"profiles": alone})
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(configPath(dir), b, 0o600); err != nil {
		return nil, err
	}
	return testLive(o, dir, names, env...), nil
}
