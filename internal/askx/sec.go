package askx

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"

	tn "github.com/muthuishere/toolnexus/golang"
)

// Keys from sec. When a call needs a key that is not in the environment and the sec command holds
// it, askx starts itself again as "sec run NAME -- askx ...": what a person would type. sec puts the
// value into the environment of that one process, takes it out of the output and logs the use; askx
// never asks sec for a value, stores one or writes one down. Only the keys of the profiles the call
// can use are asked for, and nothing has been read, spent or recorded when the switch happens.

const (
	secEnv     = "ASKX_SEC"     // off: never look in sec
	secViaEnv  = "ASKX_VIA_SEC" // set for the process sec starts: the variables it was started for
	secPrefix  = "sec:"         // key_env: sec:NAME, sec:PROJECT@ENV:NAME
	secTimeout = 10 * time.Second
)

var secRefRe = regexp.MustCompile(`^sec:((?:[A-Za-z0-9][A-Za-z0-9_./-]*)?(?:@[A-Za-z0-9][A-Za-z0-9_-]*)?:)?[A-Za-z_][A-Za-z0-9_]*$`)

// secKey is a variable a call needs and the secret that fills it. process says that it is read from
// the environment of the process, as a classifier does, and not through askx.
type secKey struct {
	env, secret string
	process     bool
}

// secAlias is the variable that carries an explicit sec: reference inside askx.
func secAlias(ref string) string {
	return "ASKX_SEC_" + strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' {
			return r
		}
		return '_'
	}, strings.TrimPrefix(ref, secPrefix))
}

// useSecRef turns key_env: sec:NAME into a variable askx reads like any other.
func (p *Profile) useSecRef() {
	if strings.HasPrefix(p.KeyEnv, secPrefix) {
		p.secRef, p.KeyEnv = p.KeyEnv, secAlias(p.KeyEnv)
	}
}

// noKey says that a profile's key is missing and how to give it.
func noKey(p *Profile, name, env string) string {
	if p.secRef != "" {
		return fmt.Sprintf("profile %q: no key from %s: sec is not installed, is switched off with %s=off, or does not hold it (sec ls)", name, p.secRef, secEnv)
	}
	return fmt.Sprintf("env var %s (profile %q key_env) is not set; set it, or keep it in sec (sec set %s) and askx finds it there", env, name, env)
}

// profileKeyEnv is the variable a profile's key is read from, "" when it needs none.
func profileKeyEnv(p *Profile) string {
	switch p.Does {
	case DoesDecision:
		if key := decisionKeyEnv(p); key != "" {
			return key
		}
		if p.URL == "" { // the backend's own variable goes to the backend's own host only
			return tn.ClassifierBackends[tn.ClassifierBackend(p.Provider)].APIKeyEnv
		}
		return ""
	case DoesImage, DoesVideo:
		return mediaKeyEnvOf(p)
	}
	return p.KeyEnv
}

// keysFor lists what the profiles need and the environment does not have.
func keysFor(lookup func(string) string, profiles ...*Profile) []secKey {
	var keys []secKey
	seen := map[string]bool{}
	add := func(p *Profile, env string) {
		if env == "" || seen[env] {
			return
		}
		seen[env] = true
		secret := env
		if p.secRef != "" && env == p.KeyEnv {
			secret = strings.TrimPrefix(p.secRef, secPrefix)
		}
		keys = append(keys, secKey{env, secret, p.Does == DoesDecision})
	}
	for _, p := range profiles {
		if p == nil {
			continue
		}
		get := lookup
		if p.Does == DoesDecision {
			get = os.Getenv // a classifier reads its key from the process, not from an .env file
		}
		if env := profileKeyEnv(p); env != "" && get(env) == "" {
			add(p, env)
		}
		// an account id or a host in the address: url: https://.../$CLOUDFLARE_ACCOUNT_ID/...
		refs := func(env string) string {
			if v := get(env); v != "" {
				return v
			}
			if envNameRe.MatchString(env) {
				add(p, env)
			}
			return ""
		}
		os.Expand(p.URL, refs)
		if p.Does == DoesDecision && p.URL == "" {
			os.Expand(tn.ClassifierBackends[tn.ClassifierBackend(p.Provider)].BaseURL, refs)
		}
	}
	return keys
}

// secBinary is the sec command, "" when askx must not or cannot use it.
func secBinary(o IO) string {
	if o.Self == "" || strings.EqualFold(o.Env(secEnv), "off") {
		return ""
	}
	bin, err := exec.LookPath("sec")
	if err != nil {
		return ""
	}
	return bin
}

// secNames lists the names sec holds, never a value. A command called sec that is something else
// does not answer with this list, and counts as no sec.
func secNames(o IO) map[string]bool {
	bin := secBinary(o)
	if bin == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), secTimeout)
	defer cancel()
	b, err := exec.CommandContext(ctx, bin, "ls", "--json").Output()
	if err != nil {
		return nil
	}
	var rows []struct{ Name, Project, Env, Type string }
	if json.Unmarshal(b, &rows) != nil {
		return nil
	}
	names := map[string]bool{}
	for _, r := range rows {
		if r.Name == "" || r.Type != "" && r.Type != "value" {
			continue
		}
		switch {
		case r.Project == "" && r.Env == "":
			names[r.Name] = true
		case r.Env == "":
			names[r.Project+":"+r.Name] = true
		default:
			names[r.Project+"@"+r.Env+":"+r.Name] = true
		}
	}
	return names
}

// throughSec runs this same command again with the keys sec holds. On macOS and Linux it takes the
// place of this process and does not return; elsewhere it waits and returns the exit code. ok is
// false when there is nothing to gain, and the call goes on and says what is missing.
func throughSec(o IO, keys []secKey) (code int, ok bool) {
	if len(keys) == 0 || o.Self == "" {
		return 0, false
	}
	tried := map[string]bool{}
	for _, v := range strings.Split(o.Env(secViaEnv), ",") {
		tried[strings.TrimPrefix(v, "+")] = true
	}
	names := secNames(o)
	var specs, vars []string
	for _, k := range keys {
		if tried[k.env] || !names[k.secret] {
			continue
		}
		spec := k.secret
		if k.env != k.secret {
			spec += "=" + k.env
		}
		name := k.env
		if k.process {
			name = "+" + name
		}
		specs, vars = append(specs, spec), append(vars, name)
	}
	if len(specs) == 0 {
		return 0, false
	}
	bin := secBinary(o)
	args := append([]string{"run", strings.Join(specs, ","), "--", o.Self}, o.args...)
	env := append(os.Environ(), secViaEnv+"="+strings.Trim(o.Env(secViaEnv)+","+strings.Join(vars, ","), ","))
	_ = syscall.Exec(bin, append([]string{bin}, args...), env) // returns only where it is not supported

	cmd := exec.Command(bin, args...)
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, o.Stdin, o.Stdout, o.Stderr
	if err := cmd.Run(); err != nil {
		if cmd.ProcessState == nil {
			return 0, false
		}
	}
	return cmd.ProcessState.ExitCode(), true
}

// holdSecKeys is the first thing the askx that sec started does. It moves the keys out of the
// environment, so that nothing it runs is given them: an agent CLI that finds ANTHROPIC_API_KEY
// would bill that key and not the person's own sign-in, and a shell command has no business with
// any. A nested askx asks sec for itself. The key of a classifier has to stay (secKey.process).
func (o *IO) holdSecKeys() {
	via := os.Getenv(secViaEnv)
	if o.Self == "" || via == "" {
		return
	}
	held := map[string]string{secViaEnv: via}
	os.Unsetenv(secViaEnv)
	for _, name := range strings.Split(via, ",") {
		if name != "" && !strings.HasPrefix(name, "+") {
			held[name] = os.Getenv(name)
			os.Unsetenv(name)
		}
	}
	env := o.Env
	o.Env = func(name string) string {
		if v, ok := held[name]; ok {
			return v
		}
		return env(name)
	}
}
