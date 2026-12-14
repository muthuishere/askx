package askx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tn "github.com/muthuishere/toolnexus/golang"
	"github.com/muthuishere/toolnexus/golang/coderuntime"
	"github.com/muthuishere/toolnexus/golang/harness/codemode"
	"github.com/muthuishere/toolnexus/golang/harness/freehand"
)

// Core tools say who supplies the built-in tools (bash, read, edit, ...) of a profile.
const (
	CoreToolNexus = "toolnexus" // default: the ToolNexus toolkit
	CoreFreehand  = "freehand"  // the ToolNexus freehand harness over the same client and toolkit
	CoreCodeMode  = "codemode"  // ToolNexus codemode harness (not landed upstream yet)
	CoreRaw       = "raw"       // no tools at all
	CoreNative    = "native"    // the provider's own agent (cli styles)
)

// CoreToolsService is the seam to the ToolNexus service that supplies a harness for a
// coretools value. Upstream has only freehand today; codemode, the node/bun runtime and the
// process ledger are still coming, so they sit behind this interface as stubs.
type CoreToolsService interface {
	Name() string
	// Harness builds the harness for profile p, running in dir. A nil harness with a nil
	// error means "no harness" (plain toolkit).
	Harness(p Profile, dir string, hooks *tn.Hooks) (tn.Harness, error)
}

type freehandService struct{}

func (freehandService) Name() string { return CoreFreehand }

func (freehandService) Harness(p Profile, dir string, _ *tn.Hooks) (tn.Harness, error) {
	// Freehand is bash + history only: hide the other ToolNexus builtins (read, edit, grep, ...).
	// MCP tools and skills stay, since they are not builtins.
	o := freehand.Options{Dir: dir, AcknowledgeTrusted: true, HideOtherBuiltins: true, Meter: &freehand.MeterOptions{}}
	if p.CostPer1MIn > 0 || p.CostPer1MOut > 0 {
		in, out := p.CostPer1MIn, p.CostPer1MOut
		o.Meter.Cost = func(u freehand.MeterUsage) (float64, bool) {
			return float64(u.PromptTokens)*in/1e6 + float64(u.CompletionTokens)*out/1e6, true
		}
	}
	h, err := tn.LookupHarness("freehand", o)
	var sm *freehand.ShellMissingError
	if errors.As(err, &sm) {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	return h, err
}

type codemodeService struct{}

func (codemodeService) Name() string { return CoreCodeMode }

// Harness runs inner ops calls through the host hooks (InnerHooks) so askx policy and audit still apply.
func (codemodeService) Harness(p Profile, dir string, hooks *tn.Hooks) (tn.Harness, error) {
	h, err := tn.LookupHarness("codemode", codemode.Options{AcknowledgeTrusted: true, InnerHooks: hooks != nil, Hooks: hooks})
	var ru *coderuntime.RuntimeUnavailableError
	if errors.As(err, &ru) {
		return nil, fmt.Errorf("%w: %v", ErrConfig, err)
	}
	return h, err
}

var coreServices = map[string]CoreToolsService{
	CoreFreehand: freehandService{},
	CoreCodeMode: codemodeService{},
}

// RegisterCoreService lets a host or test replace a core tools service.
func RegisterCoreService(s CoreToolsService) { coreServices[s.Name()] = s }

func normCore(p Profile) string {
	c := strings.ToLower(strings.TrimSpace(p.CoreTools))
	if c == "" {
		return CoreToolNexus
	}
	return c
}

// validateCoreTools checks the coretools value against the profile's style.
func validateCoreTools(name string, p Profile) error {
	switch normCore(p) {
	case CoreToolNexus, CoreFreehand, CoreCodeMode, CoreRaw:
		return nil
	case CoreNative:
		if strings.ToLower(p.Style) != "cli" {
			return fmt.Errorf("profile %q: coretools native is only valid on cli styles", name)
		}
		return nil
	}
	return fmt.Errorf("profile %q: unknown coretools %q (toolnexus|freehand|codemode|raw|native)", name, p.CoreTools)
}

// harnessFor returns the harness a profile asks for, or nil.
func harnessFor(p Profile, hooks *tn.Hooks, toolsOn bool) (tn.Harness, error) {
	if !toolsOn {
		return nil, nil // --no-tools: a harness would add its own tools
	}
	svc, ok := coreServices[normCore(p)]
	if !ok {
		return nil, nil
	}
	dir, _ := os.Getwd()
	return svc.Harness(p, dir, hooks)
}

// styleAliases maps the new connection names to the (style, preset) pairs used internally.
var styleAliases = map[string][2]string{
	"devin-grpc": {"devin", ""}, "devin-acp": {"acp", "devin"}, "devin-cli": {"cli", "devin"},
	"claude-acp": {"acp", "claude"}, "copilot-acp": {"acp", "copilot"}, "opencode-acp": {"acp", "opencode"},
	"freehand-acp": {"acp", "freehand"}, "claude-cli": {"cli", "claude"}, "copilot-cli": {"cli", "copilot"},
	"codex-cli": {"cli", "codex"}, "gemini-cli": {"cli", "gemini"}, "opencode-cli": {"cli", "opencode"},
	"freehand-cli": {"cli", "freehand"}, "muse-cli": {"cli", "muse"},
}

// normalizeStyle rewrites a new-style name (devin-acp, claude-cli, ...) to the internal
// style+preset pair. Old spellings pass through unchanged.
func normalizeStyle(p *Profile) {
	s := strings.ToLower(strings.TrimSpace(p.Style))
	if a, ok := styleAliases[s]; ok {
		p.Style = a[0]
		if p.Preset == "" {
			p.Preset = a[1]
		}
		return
	}
	p.Style = s
}

// resolveSoul loads the soul file into SystemPrompt. Relative paths resolve from the askx home.
func resolveSoul(homeDir string, p *Profile) error {
	if p.Soul == "" {
		return nil
	}
	if p.SystemPrompt != "" {
		return fmt.Errorf("%w: profile sets both soul and system_prompt; use one", ErrConfig)
	}
	path := p.Soul
	if !filepath.IsAbs(path) {
		path = filepath.Join(homeDir, path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("%w: soul: %v", ErrConfig, err)
	}
	p.SystemPrompt = stripFrontmatter(string(b))
	p.Soul = ""
	return nil
}

func stripFrontmatter(s string) string {
	t := strings.TrimLeft(s, "\ufeff")
	if strings.HasPrefix(t, "---\n") {
		if i := strings.Index(t[4:], "\n---"); i >= 0 {
			rest := t[4+i+4:]
			return strings.TrimSpace(strings.TrimPrefix(rest, "\n"))
		}
	}
	return strings.TrimSpace(s)
}
