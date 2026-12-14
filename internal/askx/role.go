package askx

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed assets/roles/*.md
var builtinRoles embed.FS

// Role is a job: instructions for the system prompt and, at most, the profile the job needs.
// It holds no tools, model or permissions; those belong to the profile.
type Role struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Profile     string `json:"profile,omitempty"`
	Path        string `json:"path,omitempty"` // empty for a ready-made role
	BuiltIn     bool   `json:"built_in"`
	Body        string `json:"instructions,omitempty"`
}

func rolesDir(h string) string { return filepath.Join(h, "roles") }

func builtinRole(name string) ([]byte, bool) {
	b, err := builtinRoles.ReadFile("assets/roles/" + name + ".md")
	return b, err == nil
}

// userRoleExists reports whether the askx home has a role file of that name.
func userRoleExists(homeDir, name string) bool {
	if !styleNameRe.MatchString(name) {
		return false
	}
	st, err := os.Stat(filepath.Join(rolesDir(homeDir), name+".md"))
	return err == nil && !st.IsDir()
}

// loadRole reads roles/NAME.md from the askx home, or else the ready-made role of that name.
func loadRole(homeDir, name string) (*Role, error) {
	if !styleNameRe.MatchString(name) {
		return nil, fmt.Errorf("invalid role name %q: use lower-case letters, digits, - and _", name)
	}
	path := filepath.Join(rolesDir(homeDir), name+".md")
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if b, ok := builtinRole(name); ok {
			return parseRole(name, "", b)
		}
		return nil, fmt.Errorf("no role %q (askx role list; or write %s)", name, path)
	}
	if err != nil {
		return nil, fmt.Errorf("role %q: %w", name, err)
	}
	return parseRole(name, path, b)
}

func parseRole(name, path string, data []byte) (*Role, error) {
	s := strings.TrimPrefix(string(data), "\xef\xbb\xbf")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	r := &Role{Name: name, Path: path, BuiltIn: path == ""}
	if rest, ok := strings.CutPrefix(s, "---\n"); ok {
		head, body, found := strings.Cut("\n"+rest, "\n---\n")
		if !found {
			if head, found = strings.CutSuffix("\n"+rest, "\n---"); !found {
				return nil, fmt.Errorf("role %q: the top block has no closing ---", name)
			}
		}
		var top struct {
			Description string `yaml:"description"`
			Profile     string `yaml:"profile"`
		}
		dec := yaml.NewDecoder(bytes.NewReader([]byte(head)))
		dec.KnownFields(true)
		if err := dec.Decode(&top); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("role %q: the top block takes only description and profile: %v", name, err)
		}
		r.Description, r.Profile = strings.TrimSpace(top.Description), strings.TrimSpace(top.Profile)
		s = body
	}
	r.Body = strings.TrimSpace(s)
	if r.Body == "" {
		return nil, fmt.Errorf("role %q has no instructions", name)
	}
	return r, nil
}

// withRole adds the role's instructions to a system prompt.
func withRole(sys string, r *Role) string {
	if r == nil {
		return sys
	}
	return sys + "\n\nYour role for this request:\n" + r.Body
}

// roleProfile is the profile a role asks for, or "".
func roleProfile(r *Role) string {
	if r == nil {
		return ""
	}
	return r.Profile
}

func roleName(r *Role) string {
	if r == nil {
		return ""
	}
	return r.Name
}

// nameCommand lets a profile or role name work as a command: askx NAME "..." is
// askx -p NAME "..." or askx --role NAME "...". Built-in commands win (Main checks them first),
// then profiles, then roles. "default" stays a plain word, so an unquoted prompt may start with it.
func nameCommand(args []string, o IO) ([]string, error) {
	name := args[0]
	if name == "default" || !styleNameRe.MatchString(name) {
		return args, nil
	}
	h := home(o.Env)
	cfg, err := loadConfig(h)
	if err != nil {
		return args, nil // ask reports the broken config
	}
	isProfile, isRole := cfg.Profiles[name] != nil, userRoleExists(h, name)
	if isProfile && isRole {
		return nil, fmt.Errorf("%q is both a profile and a role; say which: askx -p %s ... or askx --role %s ...", name, name, name)
	}
	if isProfile {
		return append([]string{"-p"}, args...), nil
	}
	if _, ready := builtinRole(name); isRole || ready {
		return append([]string{"--role"}, args...), nil
	}
	return args, nil
}

// listRoles returns the ready-made roles and the user's, by name; a user file replaces a ready-made one.
func listRoles(homeDir string) ([]Role, []string) {
	names := map[string]bool{}
	add := func(entries []fs.DirEntry) {
		for _, e := range entries {
			if n, ok := strings.CutSuffix(e.Name(), ".md"); ok && !e.IsDir() && styleNameRe.MatchString(n) {
				names[n] = true
			}
		}
	}
	ready, _ := builtinRoles.ReadDir("assets/roles")
	add(ready)
	mine, _ := os.ReadDir(rolesDir(homeDir))
	add(mine)
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	roles, problems := []Role{}, []string{}
	for _, n := range sorted {
		r, err := loadRole(homeDir, n)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		r.Body = ""
		roles = append(roles, *r)
	}
	return roles, problems
}

func roleNames(homeDir string) []string {
	names := []string{}
	roles, _ := listRoles(homeDir)
	for _, r := range roles {
		names = append(names, r.Name)
	}
	return names
}

// roleCmd: askx role list | show NAME | path
func roleCmd(args []string, o IO) int {
	h := home(o.Env)
	verb := "list"
	if len(args) > 0 {
		verb, args = args[0], args[1:]
	}
	switch verb {
	case "list":
		roles, problems := listRoles(h)
		m := map[string]any{"status": "ok", "roles": roles}
		if len(problems) > 0 {
			m["problems"] = problems
		}
		return out(o, m)
	case "show":
		if len(args) != 1 {
			return fail(o, ExitUsage, "usage: askx role show NAME")
		}
		r, err := loadRole(h, args[0])
		if err != nil {
			return fail(o, ExitConfig, "%v", err)
		}
		return out(o, map[string]any{"status": "ok", "role": r})
	case "path":
		return out(o, map[string]any{"status": "ok", "dir": rolesDir(h)})
	}
	return fail(o, ExitUsage, "unknown: askx role %s (list|show|path)", verb)
}
