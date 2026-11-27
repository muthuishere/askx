package askx

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// loadEnvFiles reads $ASKX_HOME/.env and then ~/.env (earlier file wins) into
// a map; the process environment always wins over any file. Missing files are
// fine. Only simple KEY=VALUE lines: no export, no expansion inside values.
func loadEnvFiles(env func(string) string) map[string]string {
	m := map[string]string{}
	home := env("HOME")
	for _, p := range []string{filepath.Join(env("ASKX_HOME"), ".env"), filepath.Join(home, ".env")} {
		if p == "" || p == ".env" {
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			k = strings.TrimSpace(k)
			v = strings.TrimSpace(v)
			if k == "" || env(k) != "" {
				continue // process env wins; askx .env beats ~/.env by read order
			}
			if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
				v = v[1 : len(v)-1]
			}
			if _, dup := m[k]; !dup {
				m[k] = v
			}
		}
		f.Close()
	}
	return m
}

// lookup merges the process env over the .env files.
func envLookup(env func(string) string, files map[string]string) func(string) string {
	return func(k string) string {
		if v := env(k); v != "" {
			return v
		}
		return files[k]
	}
}

// expandVal substitutes ${VAR} and $VAR in *v using the merged lookup. Unset
// variables become the empty string. Used on profile values: token, base_url,
// model, mcp_config, skills_dirs, workdir.
func expandVal(v *string, lookup func(string) string) {
	*v = os.Expand(*v, lookup)
}
