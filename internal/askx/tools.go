package askx

import (
	"errors"
	"fmt"

	tn "github.com/muthuishere/toolnexus/golang"
	"github.com/muthuishere/toolnexus/golang/coderuntime"
	"github.com/muthuishere/toolnexus/golang/harness/codemode"
	"github.com/muthuishere/toolnexus/golang/harness/freehand"
)

// harnessLookup is how a harness is found by name. A test can replace it.
var harnessLookup = tn.LookupHarness

// harnessFor returns the ToolNexus harness a tools mode asks for (spec section 6): none for
// standard and none, the freehand harness for freehand, the code mode harness for code.
// dir is the working directory of the tools; hooks are the host hooks the code mode harness
// runs its inner tool calls through, so the deny list and the audit still apply.
func harnessFor(mode, dir string, hooks *tn.Hooks) (tn.Harness, error) {
	switch mode {
	case ToolsFreehand:
		h, err := harnessLookup("freehand", freehand.Options{Dir: dir, AcknowledgeTrusted: true, Meter: &freehand.MeterOptions{}})
		var sm *freehand.ShellMissingError
		if errors.As(err, &sm) {
			return nil, fmt.Errorf("%w: tools freehand: %v", ErrConfig, err)
		}
		return h, err
	case ToolsCode:
		h, err := harnessLookup("codemode", codemode.Options{AcknowledgeTrusted: true, InnerHooks: hooks != nil, Hooks: hooks})
		var ru *coderuntime.RuntimeUnavailableError
		if errors.As(err, &ru) {
			return nil, fmt.Errorf("%w: tools code: %v", ErrConfig, err)
		}
		return h, err
	}
	return nil, nil
}

// toolkitOn says whether a tools mode gives the model a toolkit at all.
func toolkitOn(mode string) bool { return mode != ToolsNone }
