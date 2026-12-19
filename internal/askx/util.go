package askx

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	tn "github.com/muthuishere/toolnexus/golang"
)

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(s string) error { *m = append(*m, s); return nil }

// parseInterspersed lets flags and positionals mix (askx "q" -o out.txt).
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		if args[0] == "--" {
			return append(pos, args[1:]...), nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

func writeFile(p, s string) error {
	if d := filepath.Dir(p); d != "" {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("write %s: %v", p, err)
		}
	}
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		return fmt.Errorf("write %s: %v", p, err)
	}
	return nil
}

func argPath(a map[string]any) string {
	for _, k := range []string{"path", "file_path", "notebook_path"} {
		if s, ok := a[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func inside(cwd, p string) bool {
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	r, err := filepath.Rel(cwd, filepath.Clean(p))
	return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}

func relTo(cwd, p string) string {
	if !filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	if r, err := filepath.Rel(cwd, p); err == nil && !strings.HasPrefix(r, "..") {
		return r
	}
	return p
}

func hostOnly(u string) string {
	x, err := url.Parse(u)
	if err != nil || x.Host == "" {
		return ""
	}
	return x.Scheme + "://" + x.Host
}

func knownHost(u string) bool {
	h := hostOnly(u)
	return h == "https://api.openai.com" || h == "https://api.anthropic.com" || h == "https://openrouter.ai"
}

func concise(err error) string {
	var pe *tn.ProviderError
	if errors.As(err, &pe) {
		return firstLine(pe.Error(), 400)
	}
	return firstLine(err.Error(), 400)
}

func firstLine(s string, n int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > n {
		s = s[:n] + "..."
	}
	return s
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// fileWriters are the ToolNexus builtins that change files, whatever their hints say.
var fileWriters = map[string]bool{"write": true, "edit": true, "multiedit": true, "apply_patch": true, "notebook_edit": true}

// isDestructive: any tool ToolNexus hints Destructive, plus the known file writers.
func isDestructive(ev tn.BeforeToolEvent) bool {
	return fileWriters[ev.Name] || (ev.Hints != nil && ev.Hints.Destructive)
}

// insideReal reports whether p (relative to cwd) really lies inside workReal, after symlinks.
func insideReal(workReal, cwd, p string) bool {
	if strings.HasPrefix(p, "~") {
		return false
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	r, err := filepath.Rel(workReal, realPath(p))
	return err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator))
}

// errPolicyDenied aborts the ToolNexus run from a BeforeTool hook.
var errPolicyDenied = errors.New("askx policy denied a tool call")

// Denial records a single refused tool call.
type Denial struct {
	Tool   string `json:"tool"`
	Reason string `json:"reason"`
}
