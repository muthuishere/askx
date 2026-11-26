package askx

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// Permissions is the profile's tool policy. Zero value = bash allowed, workdir = cwd,
// built-in deny-list on.
type Permissions struct {
	Bash          string   `json:"bash,omitempty"`          // allow (default) | deny
	Workdir       string   `json:"workdir,omitempty"`       // "" = the directory askx runs in
	DenyCommands  []string `json:"deny_commands,omitempty"` // extra regexes, added to the built-in list
	NoDefaultDeny bool     `json:"no_default_deny,omitempty"`
}

// defaultDeny are obviously destructive shell patterns, refused before bash runs.
var defaultDeny = []struct{ re, why string }{
	{`(^|[;&|(]\s*|\s)rm\s+(-[a-zA-Z]*\s+)*-[a-zA-Z]*[rRf][a-zA-Z]*\s+(-[a-zA-Z]*\s+)*("|')?(/|~|\$HOME|\$\{HOME\})("|')?(\*|/\*)?(\s|$|;)`, "rm -rf on / or home"},
	{`(^|[;&|(]\s*|\bxargs\s+|\benv\s+)(sudo|doas|su)(\s|$)`, "privilege escalation"},
	{`(curl|wget|fetch)\b[^;&]*\|\s*(sudo\s+)?(ba|z|da|k|fi)?sh\b`, "pipe from network to shell"},
	{`(ba|z)?sh\s+(-c\s+)?["']?\$\(\s*(curl|wget)`, "run downloaded script"},
	{`\bmkfs(\.|\s)`, "format a filesystem"},
	{`\bdd\b[^;&|]*\bof=/dev/`, "write to a raw device"},
	{`>\s*/dev/(sd|disk|nvme|hd)`, "write to a raw device"},
	{`:\(\)\s*\{[^}]*:\s*\|\s*:[^}]*\}\s*;\s*:`, "fork bomb"},
	{`\bchmod\s+(-[a-zA-Z]*R[a-zA-Z]*\s+)\S+\s+/(\s|$)`, "recursive chmod on /"},
	{`\bchown\s+(-[a-zA-Z]*R[a-zA-Z]*\s+)\S+\s+/(\s|$)`, "recursive chown on /"},
	{`\b(shutdown|reboot|halt|poweroff)\b`, "power control"},
}

type compiledRule struct {
	re  *regexp.Regexp
	why string
}

type policy struct {
	bash    bool
	workdir string
	rules   []compiledRule
	outside bool
}

func buildPolicy(p Profile, cwd string, noBash bool) (*policy, error) {
	pol := &policy{bash: true, workdir: cwd, outside: p.AllowOutside}
	perm := Permissions{}
	if p.Permissions != nil {
		perm = *p.Permissions
	}
	switch strings.ToLower(perm.Bash) {
	case "", "allow":
	case "deny":
		pol.bash = false
	default:
		return nil, fmt.Errorf("permissions.bash must be allow or deny, got %q", perm.Bash)
	}
	if noBash {
		pol.bash = false
	}
	if perm.Workdir != "" {
		w := perm.Workdir
		if !filepath.IsAbs(w) {
			w = filepath.Join(cwd, w)
		}
		pol.workdir = filepath.Clean(w)
	}
	if !perm.NoDefaultDeny {
		for _, d := range defaultDeny {
			pol.rules = append(pol.rules, compiledRule{regexp.MustCompile(d.re), d.why})
		}
	}
	for _, s := range perm.DenyCommands {
		re, err := regexp.Compile(s)
		if err != nil {
			return nil, fmt.Errorf("permissions.deny_commands %q: %v", s, err)
		}
		pol.rules = append(pol.rules, compiledRule{re, "profile deny_commands"})
	}
	return pol, nil
}

// checkCommand returns a denial reason, or "".
func (pol *policy) checkCommand(cmd string) string {
	for _, r := range pol.rules {
		if r.re.MatchString(cmd) {
			return "denied command (" + r.why + ")"
		}
	}
	return ""
}

var secretish = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{8,}`),
	regexp.MustCompile(`(?i)\b([A-Z0-9_]*(KEY|TOKEN|SECRET|PASSWORD|PASSWD|_PW)[A-Z0-9_]*\s*[=:]\s*)("[^"]*"|'[^']*'|\S+)`),
	regexp.MustCompile(`(?i)(--?(password|token|api-key|key|secret)[= ])\S+`),
	regexp.MustCompile(`\b(sk|ghp|gho|xox[abp]|AKIA)[-_A-Za-z0-9]{12,}`),
}

// redactCommand keeps a command auditable without storing obvious secret values.
func redactCommand(cmd string) string {
	for i, re := range secretish {
		if i == 3 {
			cmd = re.ReplaceAllString(cmd, "[redacted]")
			continue
		}
		cmd = re.ReplaceAllString(cmd, "${1}[redacted]")
	}
	if len(cmd) > 1000 {
		cmd = cmd[:1000] + "...[cut]"
	}
	return cmd
}
