package askx

import (
	"context"
	"sort"
	"testing"

	tn "github.com/muthuishere/toolnexus/golang"
)

// Freehand must expose only bash plus its history tool, not the other ToolNexus builtins.
func TestFreehandHidesOtherBuiltins(t *testing.T) {
	h, err := harnessFor(Profile{CoreTools: CoreFreehand}, nil, true)
	if err != nil || h == nil {
		t.Fatalf("harness: %v", err)
	}
	tk, err := tn.CreateToolkit(context.Background(), tn.Options{Builtins: tn.BuiltinsConfig{BaseDir: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	defer tk.Close()
	var names []string
	h.Tools(tk).MapTools(func(tl tn.Tool) (tn.Tool, bool) { names = append(names, tl.Name); return tl, true })
	sort.Strings(names)
	for _, n := range names {
		if n == "read" || n == "edit" || n == "grep" || n == "write" {
			t.Fatalf("freehand exposes builtin %q: %v", n, names)
		}
	}
	if len(names) != 2 {
		t.Fatalf("want bash + history only, got %v", names)
	}
	t.Logf("freehand tools: %v", names)
}
