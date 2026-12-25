package askx

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"

	tn "github.com/muthuishere/toolnexus/golang"
)

var envRefFull = regexp.MustCompile("\\$\\{([A-Za-z_][A-Za-z0-9_]*)\\}")

func expandRefs(s string) string {
	return envRefFull.ReplaceAllStringFunc(s, func(m string) string {
		return os.Getenv(envRefFull.FindStringSubmatch(m)[1])
	})
}

// mcpServersOf lists the servers of an MCP config wherever ToolNexus finds them: under mcpServers,
// servers or mcp, else in the document itself, where each key is a server.
func mcpServersOf(doc map[string]any) []map[string]any {
	var out []map[string]any
	add := func(servers map[string]any) {
		for _, sv := range servers {
			if s, ok := sv.(map[string]any); ok {
				out = append(out, s)
			}
		}
	}
	wrapped := false
	for _, key := range []string{"mcpServers", "servers", "mcp"} {
		if v, ok := doc[key]; ok {
			wrapped = true
			if servers, ok := v.(map[string]any); ok {
				add(servers)
			}
		}
	}
	if !wrapped {
		add(doc)
	}
	return out
}

// loadMcpExpanded reads an mcp.json and expands ${VAR} refs in command, args, env, url and cwd
// from askx's environment (ToolNexus expands headers itself). Values never reach stdout or the audit.
func loadMcpExpanded(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("mcp config: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("mcp config %s: %v", path, err)
	}
	for _, s := range mcpServersOf(doc) {
		for _, f := range []string{"command", "url", "cwd"} {
			if v, ok := s[f].(string); ok {
				s[f] = expandRefs(v)
			}
		}
		for _, f := range []string{"command", "args"} {
			if l, ok := s[f].([]any); ok {
				for i, x := range l {
					if v, ok := x.(string); ok {
						l[i] = expandRefs(v)
					}
				}
			}
		}
		for _, f := range []string{"env", "environment"} {
			if m, ok := s[f].(map[string]any); ok {
				for k, x := range m {
					if v, ok := x.(string); ok {
						m[k] = expandRefs(v)
					}
				}
			}
		}
	}
	return doc, nil
}

// checkMcpFile reads an MCP config as a call does, without starting or reaching any server.
func checkMcpFile(path string) error {
	doc, err := loadMcpExpanded(path)
	if err != nil {
		return err
	}
	if _, err := tn.ParseMcpConfig(doc); err != nil {
		return fmt.Errorf("mcp config %s: %v", path, err)
	}
	return nil
}

// withCallEnv gives every local (stdio) server of an MCP config the variables of the call, as
// the bash tool gives them to its commands (callenv.go): a server that starts askx belongs to
// the run too. A value the file sets for one of these names is replaced, because they belong
// to the run and not to the file. Servers reached by URL start no process of ours and are left
// alone.
func withCallEnv(doc map[string]any, vars []string) {
	for _, s := range mcpServersOf(doc) {
		url, _ := s["url"].(string)
		if s["command"] == nil || s["type"] == "remote" || s["type"] != "local" && url != "" {
			continue // the rule ToolNexus tells a remote server by
		}
		field := "env" // ToolNexus reads "environment" first, then "env"
		if _, ok := s["environment"].(map[string]any); ok {
			field = "environment"
		}
		m, _ := s[field].(map[string]any)
		if m == nil {
			m = map[string]any{}
			s[field] = m
		}
		for _, kv := range vars {
			k, v, _ := strings.Cut(kv, "=")
			m[k] = v
		}
	}
}
