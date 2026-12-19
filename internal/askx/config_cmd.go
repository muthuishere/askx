package askx

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// configCmd is askx config [get KEY | set KEY VALUE | price [--refresh]].
func configCmd(args []string, o IO) int {
	h := home(o.Env)
	cfg, err := loadConfig(h)
	if err != nil {
		return fail(o, ExitConfig, "%v", err)
	}
	if len(args) == 0 {
		fmt.Fprint(o.Stdout, yamlText(shown(cfg)))
		return ExitOK
	}
	switch args[0] {
	case "get":
		if len(args) != 2 {
			return fail(o, ExitUsage, "usage: askx config get KEY")
		}
		segs := strings.Split(args[1], ".")
		if !keyPathValid(reflect.TypeOf(Config{}), segs) {
			return fail(o, ExitUsage, "no config key %q (askx config shows them all)", args[1])
		}
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(yamlText(shown(cfg))), &doc); err != nil || len(doc.Content) == 0 {
			return fail(o, ExitError, "cannot read the config back")
		}
		n := getPath(doc.Content[0], segs)
		if n == nil {
			return ExitOK // a key that is valid and not set prints nothing
		}
		if n.Kind == yaml.ScalarNode {
			fmt.Fprintln(o.Stdout, n.Value)
			return ExitOK
		}
		var buf bytes.Buffer
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		_ = enc.Encode(n)
		enc.Close()
		fmt.Fprint(o.Stdout, buf.String())
		return ExitOK
	case "set":
		if len(args) != 3 {
			return fail(o, ExitUsage, "usage: askx config set KEY VALUE")
		}
		segs := strings.Split(args[1], ".")
		if !keyPathValid(reflect.TypeOf(Config{}), segs) {
			return fail(o, ExitUsage, "no config key %q (askx config shows them all)", args[1])
		}
		err := editConfig(h, func(root *yaml.Node) error { return setPath(root, segs, yamlValue(args[2])) })
		if err != nil {
			return failEdit(o, err) // a value that would break the config is exit 3; the file is not touched
		}
		return out(o, map[string]any{"status": "ok", "key": args[1], "value": args[2]})
	case "price":
		return fail(o, ExitUsage, "askx config price is not built yet")
	}
	return fail(o, ExitUsage, "unknown: askx config %s (get|set|price)", args[0])
}

// shown is the config as the commands print it: every default filled in, no secret values.
func shown(c *Config) *Config {
	e := c.effective()
	e.Profiles = map[string]*Profile{}
	for n, p := range c.Profiles {
		e.Profiles[n] = redactProfile(p)
	}
	return e
}

func yamlText(v any) string {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	_ = enc.Encode(v)
	enc.Close()
	return buf.String()
}

// longestKey returns how many of the leading segments name a key of m together. A profile name
// may contain dots, so the longest match wins; no match is one segment.
func longestKey(m *yaml.Node, segs []string) int {
	for k := len(segs); k > 1; k-- {
		if mapGet(m, strings.Join(segs[:k], ".")) != nil {
			return k
		}
	}
	return 1
}

// getPath follows a dotted key through a mapping and returns the node, or nil.
func getPath(m *yaml.Node, segs []string) *yaml.Node {
	for len(segs) > 0 {
		if m == nil || m.Kind != yaml.MappingNode {
			return nil
		}
		k := longestKey(m, segs)
		m, segs = mapGet(m, strings.Join(segs[:k], ".")), segs[k:]
	}
	return m
}

// setPath sets the value at a dotted key, creating the mappings on the way.
func setPath(root *yaml.Node, segs []string, v *yaml.Node) error {
	m := root
	for len(segs) > 1 {
		k := longestKey(m, segs[:len(segs)-1])
		next, err := ensureMap(m, strings.Join(segs[:k], "."))
		if err != nil {
			return err
		}
		m, segs = next, segs[k:]
	}
	mapSet(m, segs[0], v)
	return nil
}

// keyPathValid reports whether a dotted key can exist in a Config, by its yaml names. A map
// takes any key; a profile name may hold dots, so every split is tried.
func keyPathValid(t reflect.Type, segs []string) bool {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if len(segs) == 0 {
		return true
	}
	switch t.Kind() {
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			name := strings.Split(t.Field(i).Tag.Get("yaml"), ",")[0]
			if name == segs[0] {
				return keyPathValid(t.Field(i).Type, segs[1:])
			}
		}
	case reflect.Map:
		for k := 1; k <= len(segs); k++ {
			if keyPathValid(t.Elem(), segs[k:]) {
				return true
			}
		}
	}
	return false
}
