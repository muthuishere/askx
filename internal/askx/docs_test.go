package askx

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// removedNames is what the build of section 18 took out of askx: the flags, commands and files of
// section 2 and the names the grep of milestone M9 looks for. No doc, help text or example may name
// one of them, because a reader would try it and get exit 2.
var removedNames = []string{
	"--coretools", "profiles.yaml", "askx jev", "askx warm", "--max-cost", "--stream-json", "soul", "template",
	"--no-tools", "--with-tools", "--no-bash", "--max-tokens-budget", "--max-turns", "--full", "--style", "--attach",
	"--with-mcp", "--skills-dir", "askx catalog", "profile create", "profile import", "config.json", "jevx",
}

func TestS18_M9_NoDocOrExampleMentionsARemovedName(t *testing.T) {
	root := "../.."
	if _, err := os.Stat(filepath.Join(root, "README.md")); err != nil {
		t.Skip("not run from a checkout: ", err)
	}
	text := map[string]bool{".md": true, ".mdx": true, ".go": true, ".astro": true, ".mjs": true, ".txt": true, ".yaml": true, ".yml": true, ".json": true, ".sh": true}
	var files []string
	for _, f := range []string{"README.md", "npm/README.md", "site/astro.config.mjs"} {
		files = append(files, filepath.Join(root, f))
	}
	for _, dir := range []string{"examples", "skills", "site/src", "docs"} { // the help and the skill have tests of their own
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case d.IsDir() && d.Name() == "node_modules":
				return fs.SkipDir
			case d.IsDir() || !text[strings.ToLower(filepath.Ext(p))]:
				return nil
			case filepath.Base(p) == "SPEC.md": // the specification names what it removed
				return nil
			}
			files = append(files, p)
			return nil
		})
		if err != nil {
			t.Fatalf("%s: %v", dir, err)
		}
	}
	if len(files) < 20 {
		t.Fatalf("expected to look at the docs, the examples and the help: %d files", len(files))
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		// a CSS property and the site theme's page layout are not a prompt template
		body := strings.ToLower(strings.NewReplacer("grid-template", "grid-layout", "template: 'splash'", "layout").Replace(string(b)))
		for _, gone := range removedNames {
			if strings.Contains(body, gone) {
				t.Errorf("%s mentions %q", strings.TrimPrefix(f, root+"/"), gone)
			}
		}
	}
}
