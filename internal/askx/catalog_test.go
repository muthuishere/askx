package askx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogProfileMetadataTemplatesAndSubagentSkills(t *testing.T) {
	homeDir := t.TempDir()
	skillsRoot := filepath.Join(t.TempDir(), "skills")

	// 1. Create specialist profiles with category, description, when_to_use, tags
	stdout, stderr, code := runRaw(homeDir, nil,
		"profile", "create", "log-triage",
		"--base-url", "http://127.0.0.1:11434/v1",
		"--model", "qwen3.5:4b",
		"--category", "ops",
		"--description", "Triage large error logs cheaply",
		"--when-to-use", "When a build or test log exceeds 200 lines",
		"--tag", "logs", "--tag", "triage",
	)
	if code != ExitOK {
		t.Fatalf("profile create log-triage: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	_, _, code = runRaw(homeDir, nil,
		"profile", "create", "vision-ocr",
		"--base-url", "http://127.0.0.1:11434/v1",
		"--model", "qwen3.5:4b",
		"--category", "vision",
		"--description", "Read text from screenshots and PDFs",
		"--when-to-use", "When inspecting an image or PDF attachment",
	)
	if code != ExitOK {
		t.Fatalf("profile create vision-ocr: code=%d", code)
	}

	// 2. Add a named template with category + when_to_use + tags
	tplDir := filepath.Join(homeDir, "templates")
	if err := os.MkdirAll(tplDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tplText := "---\ncategory: ops\ndescription: Summarize CI failures\nwhen_to_use: When a CI job fails\ntags: [ci, logs]\nprofile: log-triage\n---\nSummarize the root cause.\n"
	if err := os.WriteFile(filepath.Join(tplDir, "ci-triage.md"), []byte(tplText), 0o600); err != nil {
		t.Fatal(err)
	}

	// 3. Full catalog includes profiles + templates sorted by category
	stdout, stderr, code = runRaw(homeDir, nil, "catalog")
	if code != ExitOK {
		t.Fatalf("catalog: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	var catResp struct {
		Status  string         `json:"status"`
		Entries []CatalogEntry `json:"entries"`
	}
	if err := json.Unmarshal([]byte(stdout), &catResp); err != nil {
		t.Fatalf("unmarshal catalog: %v (%s)", err, stdout)
	}
	if len(catResp.Entries) < 3 {
		t.Fatalf("expected >=3 catalog entries, got %+v", catResp.Entries)
	}

	// 4. Filtered catalog (--category ops) returns log-triage profile + ci-triage template
	stdout, _, code = runRaw(homeDir, nil, "catalog", "--category", "ops")
	if code != ExitOK {
		t.Fatalf("catalog --category ops: code=%d", code)
	}
	if err := json.Unmarshal([]byte(stdout), &catResp); err != nil {
		t.Fatalf("unmarshal filtered catalog: %v", err)
	}
	if len(catResp.Entries) != 2 {
		t.Fatalf("expected 2 ops entries (1 profile + 1 template), got %+v", catResp.Entries)
	}
	if catResp.Entries[0].Name != "log-triage" || catResp.Entries[0].SkillName != "askx-log-triage" {
		t.Fatalf("unexpected ops profile entry: %+v", catResp.Entries[0])
	}
	if catResp.Entries[1].Kind != "template" || catResp.Entries[1].Name != "ci-triage" || catResp.Entries[1].WhenToUse != "When a CI job fails" {
		t.Fatalf("unexpected ops template entry: %+v", catResp.Entries[1])
	}

	// 5. askx skill --profile log-triage renders valid SKILL.md
	stdout, stderr, code = runRaw(homeDir, nil, "skill", "--profile", "log-triage")
	if code != ExitOK {
		t.Fatalf("skill --profile: code=%d stderr=%q", code, stderr)
	}
	for _, want := range []string{"name: askx-log-triage", "Category: ops", "Use when: When a build or test log exceeds 200 lines", "askx -p log-triage"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("rendered subagent skill missing %q:\n%s", want, stdout)
		}
	}

	// 6. askx install --subagents --dir <root> installs main skill + askx-log-triage + askx-vision-ocr
	stdout, stderr, code = runRaw(homeDir, nil, "install", "--subagents", "--dir", skillsRoot)
	if code != ExitOK {
		t.Fatalf("install --subagents: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	for _, rel := range []string{"askx/SKILL.md", "askx-log-triage/SKILL.md", "askx-vision-ocr/SKILL.md"} {
		p := filepath.Join(skillsRoot, rel)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected installed skill %s: %v", p, err)
		}
	}
	// Profiles without description/when_to_use (e.g. default/devin) are NOT exported
	if _, err := os.Stat(filepath.Join(skillsRoot, "askx-default")); err == nil {
		t.Fatalf("did not expect askx-default to be exported without description/when_to_use")
	}

	// 7. askx uninstall --subagents --dir <root> removes main + subagent skills cleanly
	stdout, stderr, code = runRaw(homeDir, nil, "uninstall", "--subagents", "--dir", skillsRoot)
	if code != ExitOK {
		t.Fatalf("uninstall --subagents: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	for _, rel := range []string{"askx", "askx-log-triage", "askx-vision-ocr"} {
		if _, err := os.Stat(filepath.Join(skillsRoot, rel)); err == nil {
			t.Fatalf("expected %s to be removed by uninstall --subagents", rel)
		}
	}
}
