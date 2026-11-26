package askx

import (
	"fmt"
	"os"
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
// They are matched against the raw command and against an unquoted, unescaped copy,
// so bash -c '...', eval "...", \sudo and quoting do not hide them. rm and find are
// also checked structurally (checkStructural). This is an accident guard, NOT a sandbox.
var defaultDeny = []struct{ re, why string }{
	{"(^|[;&|(\x60]\\s*|\\$\\(\\s*|(\\b(xargs|env|command|exec|nohup|time|nice|eval)|\\s-c)\\s+|\\b[A-Za-z_][A-Za-z0-9_]*=\\S*\\s+)(\\S*/)?(sudo|doas|su|pkexec)(\\s|$)", "privilege escalation"},
	{"\\|\\s*(sudo\\s+)?(\\S*/)?(ba|z|da|k|fi|c|tc)?sh(\\s+-s)?\\s*($|[;&|)])", "pipe into a shell"},
	{"\\|\\s*(\\S*/)?(python3?|perl|ruby|node)\\s*(-\\s*)?($|[;&|)])", "pipe into an interpreter"},
	{"(ba|z|da|k)?sh\\s+(-c\\s+)?[\"']?\\$\\(\\s*(curl|wget)", "run downloaded script"},
	{"(source|\\.)\\s+<\\(\\s*(curl|wget)", "run downloaded script"},
	{"\\b(curl|wget)\\b[^\\n]*(;|&&|\\|\\||\\n)[^\\n]*(\\b(ba|z|da|k)?sh\\s+\\S|\\bsource\\s+\\S|\\bchmod\\s+[^\\n]*\\+x)", "download then execute"},
	{"\\bmkfs(\\.|\\s)", "format a filesystem"},
	{"\\bdd\\b[^;&|]*\\bof=/dev/", "write to a raw device"},
	{">\\s*/dev/(sd|disk|nvme|hd|rdisk)", "write to a raw device"},
	{":\\(\\)\\s*\\{[^}]*:\\s*\\|\\s*:[^}]*\\}\\s*;\\s*:", "fork bomb"},
	{"\\b(chmod|chown|chgrp)\\s+(-[a-zA-Z]*R[a-zA-Z]*|--recursive)\\s+(\\S+\\s+)*(/|~|\\$HOME|\\$\\{HOME\\})/?\\*?(\\s|$)", "recursive permission change on / or home"},
	{"(^|[;&|(]\\s*|\\s)(shutdown|reboot|halt|poweroff)(\\s|$)", "power control"},
	{"\\bdiskutil\\s+(erase|zero|secureErase|partitionDisk)", "erase a disk"},
}

// dangerRoot matches targets whose recursive removal destroys a system or a home.
var dangerRoot = regexp.MustCompile("^(/|/\\*|~|~/|~/\\*|\\$HOME|\\$HOME/|\\$HOME/\\*|\\$\\{HOME\\}|\\$\\{HOME\\}/|\\$\\{HOME\\}/\\*|/(usr|etc|bin|sbin|var|opt|lib|boot|home|Users|System|Library|Applications|private)/?\\*?)$")
var relAll = regexp.MustCompile("^(\\.|\\./|\\./\\*|\\*|\\.\\.|\\.\\./?\\*?)$")
var segSplit = regexp.MustCompile(";|&&|\\|\\||\\||\\n|\\$\\(|\x60|\\(|\\)")
var envAssign = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*=")
var wrappers = map[string]bool{"sudo": true, "doas": true, "command": true, "exec": true, "env": true, "nohup": true, "time": true, "nice": true, "xargs": true, "eval": true, "builtin": true}
var shells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true}

// unquote strips quotes and backslash escapes so wrappers cannot hide a command.
func unquote(s string) string {
	return strings.NewReplacer("'", " ", "\"", " ", "\\", "").Replace(s)
}

func base(tok string) string {
	if i := strings.LastIndex(tok, "/"); i >= 0 && i < len(tok)-1 {
		return tok[i+1:]
	}
	return tok
}

// checkStructural catches recursive rm and find -delete on / or home, also after cd.
func checkStructural(cmd string) string {
	dangerCwd := false
	for _, seg := range segSplit.Split(unquote(cmd), -1) {
		toks := strings.Fields(seg)
		for len(toks) > 0 { // drop wrappers: sudo, env, VAR=x, bash -c, eval, ...
			b := base(toks[0])
			if wrappers[b] || envAssign.MatchString(toks[0]) {
				toks = toks[1:]
				continue
			}
			if shells[b] && len(toks) > 1 && toks[1] == "-c" {
				toks = toks[2:]
				continue
			}
			break
		}
		if len(toks) == 0 {
			continue
		}
		switch base(toks[0]) {
		case "cd", "pushd":
			dangerCwd = len(toks) == 1 || dangerRoot.MatchString(toks[1])
		case "rm", "rmdir", "srm":
			rec := false
			var targets []string
			for _, t := range toks[1:] {
				switch {
				case t == "--recursive" || t == "--dir":
					rec = true
				case strings.HasPrefix(t, "--"):
				case strings.HasPrefix(t, "-") && len(t) > 1:
					if strings.ContainsAny(t[1:], "rR") {
						rec = true
					}
				default:
					targets = append(targets, t)
				}
			}
			if !rec {
				continue
			}
			for _, t := range targets {
				if dangerRoot.MatchString(t) || (dangerCwd && relAll.MatchString(t)) {
					return "denied command (recursive rm on / or home)"
				}
			}
		case "find":
			hasRoot, del := false, false
			for i, t := range toks[1:] {
				if dangerRoot.MatchString(t) || (dangerCwd && relAll.MatchString(t)) {
					hasRoot = true
				}
				if t == "-delete" || ((t == "-exec" || t == "-execdir" || t == "-ok") && i+2 < len(toks) && base(toks[i+2]) == "rm") {
					del = true
				}
			}
			if hasRoot && del {
				return "denied command (find -delete on / or home)"
			}
		}
	}
	return ""
}

type compiledRule struct {
	re  *regexp.Regexp
	why string
}

type policy struct {
	bash       bool
	workdir    string
	rules      []compiledRule
	outside    bool
	structural bool // the rm/find checks, part of the default deny-list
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
		pol.structural = true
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
	flat := unquote(cmd)
	for _, r := range pol.rules {
		if r.re.MatchString(cmd) || r.re.MatchString(flat) {
			return "denied command (" + r.why + ")"
		}
	}
	if pol.structural {
		return checkStructural(cmd)
	}
	return ""
}

var secretish = []*regexp.Regexp{
	regexp.MustCompile("(?i)(bearer\\s+)[A-Za-z0-9._~+/=-]{8,}"),
	regexp.MustCompile("(?i)\\b([A-Z0-9_]*(KEY|TOKEN|SECRET|PASSWORD|PASSWD|_PW|_PAT)[A-Z0-9_]*\\s*[=:]\\s*)(\"[^\"]*\"|'[^']*'|\\S+)"),
	regexp.MustCompile("(?i)(--?(password|token|api-key|key|secret|pat)[= ])\\S+"),
	regexp.MustCompile("(://[^/\\s:@]+:)[^@\\s/]+(@)"),
}

var tokenLike = regexp.MustCompile("\\b(sk-|sk_|ghp_|gho_|ghs_|github_pat_|glpat-|xox[abp]-|AKIA|AIza|ya29\\.)[-_A-Za-z0-9.]{8,}")

// redactCommand keeps text auditable without storing obvious secret values.
func redactCommand(cmd string) string {
	cmd = tokenLike.ReplaceAllString(cmd, "[redacted]")
	for i, re := range secretish {
		if i == 3 {
			cmd = re.ReplaceAllString(cmd, "${1}[redacted]${2}")
			continue
		}
		cmd = re.ReplaceAllString(cmd, "${1}[redacted]")
	}
	if len(cmd) > 1000 {
		cmd = cmd[:1000] + "...[cut]"
	}
	return cmd
}

// realPath resolves p component by component with Lstat/Readlink, so a symlink is
// followed even when its target does not exist (a dangling link to an outside file
// is judged at its target, not at the link). Loops resolve to an impossible path.
func realPath(p string) string {
	return resolvePath(filepath.Clean(p), 0)
}

func resolvePath(p string, depth int) string {
	if depth > 40 {
		return string(filepath.Separator) + "askx-symlink-loop" + string(filepath.Separator) + "denied"
	}
	vol := filepath.VolumeName(p)
	parts := strings.Split(strings.TrimPrefix(p[len(vol):], string(filepath.Separator)), string(filepath.Separator))
	cur := vol + string(filepath.Separator)
	for i, part := range parts {
		if part == "" {
			continue
		}
		next := filepath.Join(cur, part)
		fi, err := os.Lstat(next)
		if err != nil { // missing: the rest cannot contain links yet
			return filepath.Join(append([]string{next}, parts[i+1:]...)...)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			t, err := os.Readlink(next)
			if err != nil {
				return string(filepath.Separator) + "askx-unreadable-link" + string(filepath.Separator) + "denied"
			}
			if !filepath.IsAbs(t) {
				t = filepath.Join(cur, t)
			}
			return resolvePath(filepath.Clean(filepath.Join(append([]string{t}, parts[i+1:]...)...)), depth+1)
		}
		cur = next
	}
	return cur
}

var patchPathRe = regexp.MustCompile("(?m)^\\*\\*\\*\\s*(Add File|Update File|Delete File|Move to):\\s*(.+?)\\s*$")

// toolPaths returns every filesystem path a tool call would touch: the usual path
// arguments plus the paths named inside apply_patch patch text.
func toolPaths(args map[string]any) []string {
	var out []string
	for _, k := range []string{"path", "file_path", "filePath", "notebook_path", "target", "destination", "dest", "to", "from", "source"} {
		if s, ok := args[k].(string); ok && s != "" {
			out = append(out, s)
		}
	}
	for _, k := range []string{"patchText", "patch", "input", "diff"} {
		if s, ok := args[k].(string); ok {
			for _, m := range patchPathRe.FindAllStringSubmatch(s, -1) {
				out = append(out, m[2])
			}
		}
	}
	return out
}
