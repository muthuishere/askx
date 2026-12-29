package askx

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// configFile is the one config file (spec section 16.1). It holds the global settings, the
// default profile for each type and every profile.
const configFile = "askx.yaml"

// Config is askx.yaml (spec section 16.2). Every field is optional; the accessors below give
// the value in force, defaults included.
type Config struct {
	Budget       BudgetLimits        `yaml:"budget,omitempty"`
	Approve      string              `yaml:"approve,omitempty"`
	ApproveTTL   string              `yaml:"approve_ttl,omitempty"`
	Tools        string              `yaml:"tools,omitempty"`
	Depth        *int                `yaml:"depth,omitempty"`
	Guard        string              `yaml:"guard,omitempty"`
	DenyList     string              `yaml:"deny_list,omitempty"`
	Audit        AuditSettings       `yaml:"audit,omitempty"`
	Chat         ChatSettings        `yaml:"chat,omitempty"`
	PriceHook    string              `yaml:"price_hook,omitempty"`
	PriceTTL     string              `yaml:"price_ttl,omitempty"`
	DefaultPrice *Price              `yaml:"default_price,omitempty"`
	Decide       DecideBands         `yaml:"decide,omitempty"`
	Defaults     Defaults            `yaml:"defaults,omitempty"`
	Profiles     map[string]*Profile `yaml:"profiles,omitempty"`
}

// BudgetLimits is a budget as config, profiles and agents write it: tokens (200k, 1m or none)
// and USD (a number or none). Both are text here so the file keeps the spelling the user chose.
type BudgetLimits struct {
	Tokens string `yaml:"tokens,omitempty" json:"tokens,omitempty"`
	USD    string `yaml:"usd,omitempty" json:"usd,omitempty"`
}

// AuditSettings is the audit block of the config.
type AuditSettings struct {
	Content  *bool `yaml:"content,omitempty"`
	KeepDays *int  `yaml:"keep_days,omitempty"`
}

// ChatSettings is the chat block of the config. The page of askx serve --chat is new, so it is off
// until a person turns it on here.
type ChatSettings struct {
	Enabled *bool  `yaml:"enabled,omitempty"`
	Agent   string `yaml:"agent,omitempty"`  // who a new conversation starts with: @AGENT or a profile
	Events  *bool  `yaml:"events,omitempty"` // whether agents with when start by themselves
}

// Price is a USD rate: per 1M tokens (in, out, cached) or per image or second (unit).
type Price struct {
	In     *float64 `yaml:"in,omitempty" json:"in,omitempty"`
	Out    *float64 `yaml:"out,omitempty" json:"out,omitempty"`
	Cached *float64 `yaml:"cached,omitempty" json:"cached,omitempty"`
	Unit   *float64 `yaml:"unit,omitempty" json:"unit,omitempty"`
}

// DecideBands are the probabilities at or above which a decision is yes, and at or below which
// it is no (spec section 3). Both ends are inclusive.
type DecideBands struct {
	Yes *float64 `yaml:"yes,omitempty"`
	No  *float64 `yaml:"no,omitempty"`
}

// Defaults names the profile used for each type when no profile is given.
type Defaults struct {
	Text     string `yaml:"text,omitempty" json:"text,omitempty"`
	Image    string `yaml:"image,omitempty" json:"image,omitempty"`
	Video    string `yaml:"video,omitempty" json:"video,omitempty"`
	Decision string `yaml:"decision,omitempty" json:"decision,omitempty"`
}

// Profile is one place a call can go: one provider, one key, one model, one type.
type Profile struct {
	Does        string            `yaml:"does" json:"does"`
	Provider    string            `yaml:"provider" json:"provider"`
	Model       string            `yaml:"model,omitempty" json:"model,omitempty"`
	URL         string            `yaml:"url,omitempty" json:"url,omitempty"`
	KeyEnv      string            `yaml:"key_env,omitempty" json:"key_env,omitempty"`
	MCP         string            `yaml:"mcp,omitempty" json:"mcp,omitempty"`
	Skills      []string          `yaml:"skills,omitempty" json:"skills,omitempty"`
	Tools       string            `yaml:"tools,omitempty" json:"tools,omitempty"`
	Budget      *BudgetLimits     `yaml:"budget,omitempty" json:"budget,omitempty"`
	Price       *Price            `yaml:"price,omitempty" json:"price,omitempty"`
	Cost        string            `yaml:"cost,omitempty" json:"cost,omitempty"`
	Fallback    []string          `yaml:"fallback,omitempty" json:"fallback,omitempty"`
	Timeout     string            `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	Command     string            `yaml:"command,omitempty" json:"command,omitempty"`
	Args        []string          `yaml:"args,omitempty" json:"args,omitempty"`
	Env         map[string]string `yaml:"env,omitempty" json:"env,omitempty"`
	Description string            `yaml:"description,omitempty" json:"description,omitempty"`

	secRef string // key_env as written, when it is a sec: reference (sec.go)
}

// Values in force when the file leaves a setting out.
const (
	defaultTokenBudget = "1m"
	defaultApprove     = "deny"
	defaultTools       = "standard"
	defaultDepth       = 3
	defaultKeepDays    = 30
	defaultApproveTTL  = time.Hour
	defaultPriceTTL    = 24 * time.Hour
	defaultYesBand     = 0.8
	defaultNoBand      = 0.2
)

// Tool modes (spec section 6).
const (
	ToolsStandard = "standard"
	ToolsNone     = "none"
	ToolsFreehand = "freehand"
	ToolsCode     = "code"
	ToolsOwn      = "own" // a cli profile's program uses its own tools; askx gives it none and sees none
)

var toolModes = []string{ToolsStandard, ToolsNone, ToolsFreehand, ToolsCode, ToolsOwn}

// Approval modes (spec section 9).
const (
	ApproveDeny   = "deny"
	ApproveAsk    = "ask"
	ApproveBypass = "bypass"
)

// ApproveEvery is what an agent file may set: every change is put to someone, inside the folder too. It
// is not a mode of a call or of the config, and it can only tighten what those allow.
const ApproveEvery = "every"

var approveModes = []string{ApproveDeny, ApproveAsk, ApproveBypass}

func oneOf(s string, set []string) bool {
	for _, v := range set {
		if s == v {
			return true
		}
	}
	return false
}

func (c *Config) approveMode() string { return firstNonEmpty(c.Approve, defaultApprove) }
func (c *Config) toolsMode() string   { return firstNonEmpty(c.Tools, defaultTools) }
func (c *Config) guardOn() bool       { return c.Guard == "on" }
func (c *Config) denyListOn() bool    { return c.DenyList != "off" }
func (c *Config) auditContent() bool  { return c.Audit.Content != nil && *c.Audit.Content }
func (c *Config) maxDepth() int       { return intOr(c.Depth, defaultDepth) }
func (c *Config) chatEnabled() bool   { return c.Chat.Enabled != nil && *c.Chat.Enabled }
func (c *Config) chatEvents() bool    { return c.Chat.Events != nil && *c.Chat.Events }
func (c *Config) auditKeepDays() int  { return intOr(c.Audit.KeepDays, defaultKeepDays) }
func (c *Config) yesBand() float64    { return floatOr(c.Decide.Yes, defaultYesBand) }
func (c *Config) noBand() float64     { return floatOr(c.Decide.No, defaultNoBand) }
func (c *Config) approveTTL() time.Duration {
	d, _ := parseDuration(c.ApproveTTL)
	if d <= 0 {
		return defaultApproveTTL
	}
	return d
}
func (c *Config) priceTTL() time.Duration {
	d, _ := parseDuration(c.PriceTTL)
	if d <= 0 {
		return defaultPriceTTL
	}
	return d
}

// tokenBudget is the global token limit: the configured one, or the default of 1m.
func (c *Config) tokenBudget() limit {
	l, _ := parseTokenLimit(firstNonEmpty(c.Budget.Tokens, defaultTokenBudget))
	return l
}

// usdBudget is the global USD limit; not set means none.
func (c *Config) usdBudget() limit {
	l, _ := parseUSDLimit(c.Budget.USD)
	if !l.set {
		return limit{set: true, none: true}
	}
	return l
}

func intOr(p *int, def int) int {
	if p == nil {
		return def
	}
	return *p
}

func floatOr(p *float64, def float64) float64 {
	if p == nil {
		return def
	}
	return *p
}

// defaultFor returns the profile name configured for a type, or "".
func (c *Config) defaultFor(does string) string {
	switch does {
	case DoesText:
		return c.Defaults.Text
	case DoesImage:
		return c.Defaults.Image
	case DoesVideo:
		return c.Defaults.Video
	case DoesDecision:
		return c.Defaults.Decision
	}
	return ""
}

// profileFor is the profile a call of that type uses when it names none. A decision runs on the text
// default until there is a decision default: what askx init leaves with only agent CLIs around.
func (c *Config) profileFor(does string) string {
	if does == DoesDecision {
		return firstNonEmpty(c.Defaults.Decision, c.Defaults.Text)
	}
	return c.defaultFor(does)
}

func (c *Config) names() []string {
	var n []string
	for k := range c.Profiles {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}

func home(env func(string) string) string {
	if h := env("ASKX_HOME"); h != "" {
		return h
	}
	if x := env("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "askx")
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".config", "askx")
}

func configPath(h string) string { return filepath.Join(h, configFile) }

var profileNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// parseConfig reads askx.yaml text. Unknown keys are an error that names the key.
func parseConfig(b []byte) (*Config, error) {
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
		return nil, yamlProblem(err)
	}
	if c.Profiles == nil {
		c.Profiles = map[string]*Profile{}
	}
	for n, p := range c.Profiles {
		if p == nil {
			return nil, fmt.Errorf("profile %q is empty", n)
		}
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	for _, p := range c.Profiles {
		p.useSecRef()
	}
	return &c, nil
}

var (
	unknownKeyRe  = regexp.MustCompile(`line (\d+): field (\S+) not found in type \S+`)
	yamlLineErrRe = regexp.MustCompile(`^yaml: line (\d+): (.*)$`)
)

// yamlProblem turns a YAML decoding error into one that names the key and line.
func yamlProblem(err error) error {
	var te *yaml.TypeError
	if errors.As(err, &te) {
		var msgs []string
		for _, e := range te.Errors {
			if m := unknownKeyRe.FindStringSubmatch(e); m != nil {
				msgs = append(msgs, fmt.Sprintf("line %s: unknown key %q", m[1], m[2]))
				continue
			}
			msgs = append(msgs, e)
		}
		return errors.New(strings.Join(msgs, "; "))
	}
	if m := yamlLineErrRe.FindStringSubmatch(err.Error()); m != nil {
		return fmt.Errorf("line %s: %s", m[1], m[2])
	}
	return err
}

// loadConfig reads $ASKX_HOME/askx.yaml. A missing file is an empty config, so init and the
// config commands work on a fresh machine; a leftover profiles.yaml is refused (no migration).
func loadConfig(h string) (*Config, error) {
	b, err := os.ReadFile(configPath(h))
	if errors.Is(err, os.ErrNotExist) {
		if _, perr := os.Stat(filepath.Join(h, "profiles.yaml")); perr == nil {
			return nil, fmt.Errorf("%s has no %s and profiles.yaml is no longer read; run: askx init", h, configFile)
		}
		return &Config{Profiles: map[string]*Profile{}}, nil
	}
	if err != nil {
		return nil, err
	}
	c, err := parseConfig(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", configPath(h), err)
	}
	return c, nil
}

// validate checks every value and every profile. The first problem found is returned, with
// the key path in it.
func (c *Config) validate() error {
	if c.Approve != "" && !oneOf(c.Approve, approveModes) {
		return fmt.Errorf("approve: %q is not one of %s", c.Approve, strings.Join(approveModes, ", "))
	}
	if c.Tools != "" && !oneOf(c.Tools, toolModes) {
		return fmt.Errorf("tools: %q is not one of %s", c.Tools, strings.Join(toolModes, ", "))
	}
	if c.Tools == ToolsOwn {
		return fmt.Errorf("tools: own is for one cli profile or agent, not for every call")
	}
	if c.Guard != "" && !oneOf(c.Guard, []string{"on", "off"}) {
		return fmt.Errorf("guard: %q is not on or off", c.Guard)
	}
	if c.guardOn() && c.Defaults.Decision == "" {
		return fmt.Errorf("guard: on needs defaults.decision, the profile that rates each tool call (askx config set defaults.decision NAME)")
	}
	if c.DenyList != "" && !oneOf(c.DenyList, []string{"on", "off"}) {
		return fmt.Errorf("deny_list: %q is not on or off", c.DenyList)
	}
	if _, err := parseTokenLimit(c.Budget.Tokens); err != nil {
		return fmt.Errorf("budget.tokens: %v", err)
	}
	if _, err := parseUSDLimit(c.Budget.USD); err != nil {
		return fmt.Errorf("budget.usd: %v", err)
	}
	if _, err := parseDuration(c.ApproveTTL); err != nil {
		return fmt.Errorf("approve_ttl: %v", err)
	}
	if _, err := parseDuration(c.PriceTTL); err != nil {
		return fmt.Errorf("price_ttl: %v", err)
	}
	if c.PriceHook != "" && !hookPathOK(c.PriceHook) {
		return fmt.Errorf("price_hook: %q must be an absolute path or start with ~/ (the hook is run as given, never looked up on PATH)", c.PriceHook)
	}
	if c.Depth != nil && *c.Depth < 0 {
		return fmt.Errorf("depth: must be 0 or more")
	}
	if c.Audit.KeepDays != nil && *c.Audit.KeepDays < 0 {
		return fmt.Errorf("audit.keep_days: must be 0 or more")
	}
	if err := checkPrice("default_price", c.DefaultPrice, false); err != nil {
		return err
	}
	yes, no := c.yesBand(), c.noBand()
	if yes > 1 || no < 0 || no >= yes {
		return fmt.Errorf("decide: need 0 <= no < yes <= 1 (got no %v, yes %v)", no, yes)
	}
	for _, n := range c.names() {
		if err := c.validateProfile(n, c.Profiles[n]); err != nil {
			return err
		}
	}
	for _, n := range c.names() {
		if _, err := resolveFallbackChain(c, n); err != nil {
			return fmt.Errorf("profiles.%s.fallback: %v", n, err)
		}
	}
	for _, d := range []struct{ key, name, does string }{
		{"defaults.text", c.Defaults.Text, DoesText},
		{"defaults.image", c.Defaults.Image, DoesImage},
		{"defaults.video", c.Defaults.Video, DoesVideo},
		{"defaults.decision", c.Defaults.Decision, DoesDecision},
	} {
		if d.name == "" {
			continue
		}
		p, ok := c.Profiles[d.name]
		if !ok {
			return fmt.Errorf("%s: no profile %q", d.key, d.name)
		}
		// A decision default may be a text profile: the schema fallback of section 3.
		if p.Does != d.does && !(d.does == DoesDecision && p.Does == DoesText) {
			return fmt.Errorf("%s: profile %q does %s, not %s", d.key, d.name, p.Does, d.does)
		}
	}
	return nil
}

func checkPrice(key string, p *Price, allowUnit bool) error {
	if p == nil {
		return nil
	}
	for _, f := range []struct {
		name string
		v    *float64
	}{{"in", p.In}, {"out", p.Out}, {"cached", p.Cached}, {"unit", p.Unit}} {
		if f.v != nil && *f.v < 0 {
			return fmt.Errorf("%s.%s: must be 0 or more", key, f.name)
		}
	}
	if p.Unit != nil && (p.In != nil || p.Out != nil || p.Cached != nil) {
		return fmt.Errorf("%s: give in, out and cached (per 1M tokens) or unit (per image or second), not both", key)
	}
	if !allowUnit && p.Unit != nil {
		return fmt.Errorf("%s.unit: only a media profile has a unit price", key)
	}
	return nil
}

func (c *Config) validateProfile(name string, p *Profile) error {
	key := "profiles." + name
	if !profileNameRe.MatchString(name) {
		return fmt.Errorf("%s: a profile name is letters, digits, dot, dash and underscore", key)
	}
	if p.Does == "" {
		return fmt.Errorf("%s.does: required (%s)", key, strings.Join(doesValues, ", "))
	}
	if !validDoes(p.Does) {
		return fmt.Errorf("%s.does: %q is not one of %s", key, p.Does, strings.Join(doesValues, ", "))
	}
	if p.Provider == "" {
		return fmt.Errorf("%s.provider: required for does: %s (%s)", key, p.Does, strings.Join(providerNames(p.Does), ", "))
	}
	if err := checkProvider(name, p); err != nil {
		return fmt.Errorf("%s.provider: %v", key, err)
	}
	if p.Does == DoesDecision && p.Provider == "custom" && strings.TrimSpace(p.URL) == "" {
		return fmt.Errorf("%s.url: required for the custom decision provider, which has no endpoint of its own", key)
	}
	if looksLikeSecret(p.KeyEnv) && !secRefRe.MatchString(p.KeyEnv) {
		return fmt.Errorf("%s.key_env: must be an env var NAME or sec:NAME, not a key (value not shown)", key)
	}
	if p.Does != DoesText {
		switch {
		case p.MCP != "":
			return fmt.Errorf("%s.mcp: only a text profile has tools", key)
		case len(p.Skills) > 0:
			return fmt.Errorf("%s.skills: only a text profile has tools", key)
		case p.Tools != "":
			return fmt.Errorf("%s.tools: only a text profile has tools", key)
		}
	}
	if p.Tools != "" && !oneOf(p.Tools, toolModes) {
		return fmt.Errorf("%s.tools: %q is not one of %s", key, p.Tools, strings.Join(toolModes, ", "))
	}
	if p.Tools == ToolsOwn && p.Provider != "cli" {
		return fmt.Errorf("%s.tools: %s", key, ownNeedsCLI)
	}
	if !usesCommand(p) && (p.Command != "" || len(p.Args) > 0 || len(p.Env) > 0) {
		return fmt.Errorf("%s: command, args and env are only for the cli and acp providers", key)
	}
	if p.Budget != nil {
		if _, err := parseTokenLimit(p.Budget.Tokens); err != nil {
			return fmt.Errorf("%s.budget.tokens: %v", key, err)
		}
		if _, err := parseUSDLimit(p.Budget.USD); err != nil {
			return fmt.Errorf("%s.budget.usd: %v", key, err)
		}
	}
	if err := checkPrice(key+".price", p.Price, p.Does == DoesImage || p.Does == DoesVideo); err != nil {
		return err
	}
	if p.Cost != "" {
		if p.Does != DoesImage && p.Does != DoesVideo {
			return fmt.Errorf("%s.cost: only an image or video profile has a cost per unit", key)
		}
		if _, err := parseSize(p.Cost); err != nil {
			return fmt.Errorf("%s.cost: %v", key, err)
		}
	}
	if _, err := parseDuration(p.Timeout); err != nil {
		return fmt.Errorf("%s.timeout: %v", key, err)
	}
	for _, fb := range p.Fallback {
		o, ok := c.Profiles[strings.TrimSpace(fb)]
		if !ok || o == nil {
			return fmt.Errorf("%s.fallback: no profile %q", key, fb)
		}
		if o.Does != p.Does {
			return fmt.Errorf("%s.fallback: %q does %s, but this profile does %s", key, fb, o.Does, p.Does)
		}
	}
	return nil
}

// expandConfigPath expands ${VAR} and then a leading ~ (alone, or before a slash) in a path a
// profile keeps (mcp, skills), the way price_hook expands it.
func expandConfigPath(s string, lookup func(string) string) string {
	if lookup == nil {
		lookup = os.Getenv
	}
	expandVal(&s, lookup)
	return expandHookPath(s, lookup)
}

// looksLikeSecret reports whether a key_env value is a key itself rather than an env var name.
func looksLikeSecret(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
			return true
		}
	}
	return strings.HasPrefix(s, "sk-") || len(s) > 64
}

// --- editing the file ------------------------------------------------------------------

// editConfig reads askx.yaml as a YAML tree, lets fn change it, checks that the result is
// still a valid config and writes it back (mode 0600, atomically). Comments and the order of
// keys the user wrote are kept, and nothing but what fn changes is touched.
func editConfig(h string, fn func(root *yaml.Node) error) error {
	path := configPath(h)
	if err := os.MkdirAll(h, 0o700); err != nil {
		return fmt.Errorf("%w: %v", ErrIO, err)
	}
	// two commands that edit at once take turns; without a lock file the edit still goes ahead
	if lf, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		defer lf.Close()
		if lockFile(lf) == nil {
			defer unlockFile(lf)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var doc yaml.Node
	if len(bytes.TrimSpace(b)) > 0 {
		if err := yaml.Unmarshal(b, &doc); err != nil {
			return fmt.Errorf("%s: %v", path, yamlProblem(err))
		}
	}
	if doc.Kind == 0 {
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return fmt.Errorf("%s: the top level must be a mapping", path)
	}
	encode := func() ([]byte, error) {
		var buf bytes.Buffer
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(&doc); err != nil {
			return nil, err
		}
		enc.Close()
		return buf.Bytes(), nil
	}
	before, err := encode()
	if err != nil {
		return err
	}
	if err := fn(root); err != nil {
		return err
	}
	after, err := encode()
	if err != nil {
		return err
	}
	if _, err := parseConfig(after); err != nil {
		return err
	}
	if st, serr := os.Stat(path); serr == nil && bytes.Equal(before, after) { // the person's own layout stays
		if st.Mode().Perm() != 0o600 {
			if err := os.Chmod(path, 0o600); err != nil {
				return fmt.Errorf("%w: %v", ErrIO, err)
			}
		}
		return nil
	}
	if err := writeAtomic(path, after, 0o600); err != nil {
		return fmt.Errorf("%w: %v", ErrIO, err)
	}
	return nil
}

// dropDangling takes out what names a profile that is not there, or one of another type: a default
// and a fallback. One such name makes the whole config fail to load, askx init included. It returns
// what it took out.
func dropDangling(root *yaml.Node) (fixed []string) {
	ps := mapGet(root, "profiles")
	does := func(name string) string {
		if ps == nil || ps.Kind != yaml.MappingNode {
			return ""
		}
		if p := mapGet(ps, strings.TrimSpace(name)); p != nil && p.Kind == yaml.MappingNode {
			if d := mapGet(p, "does"); d != nil {
				return d.Value
			}
		}
		return ""
	}
	if ds := mapGet(root, "defaults"); ds != nil && ds.Kind == yaml.MappingNode {
		for _, d := range []string{DoesText, DoesImage, DoesVideo, DoesDecision} {
			if v := mapGet(ds, d); v != nil && v.Kind == yaml.ScalarNode && v.Value != "" && does(v.Value) != d && !(d == DoesDecision && does(v.Value) == DoesText) {
				mapDel(ds, d)
				fixed = append(fixed, fmt.Sprintf("defaults.%s named %q, which is not a %s profile", d, v.Value, d))
			}
		}
	}
	if ps == nil || ps.Kind != yaml.MappingNode {
		return fixed
	}
	for i := 0; i+1 < len(ps.Content); i += 2 {
		name, p := ps.Content[i].Value, ps.Content[i+1]
		if p.Kind != yaml.MappingNode {
			continue
		}
		fb := mapGet(p, "fallback")
		if fb == nil || fb.Kind != yaml.SequenceNode {
			continue
		}
		var keep []*yaml.Node
		for _, n := range fb.Content {
			if does(n.Value) == does(name) {
				keep = append(keep, n)
				continue
			}
			fixed = append(fixed, fmt.Sprintf("profiles.%s.fallback named %q, which is not a %s profile", name, n.Value, does(name)))
		}
		if len(keep) == 0 {
			mapDel(p, "fallback")
		} else {
			fb.Content = keep
		}
	}
	return fixed
}

// effective returns the config with every default filled in, as the commands show it.
func (c *Config) effective() *Config {
	e := *c
	e.Budget.Tokens = c.tokenBudget().tokens()
	e.Budget.USD = c.usdBudget().String()
	e.Approve = c.approveMode()
	e.ApproveTTL = firstNonEmpty(c.ApproveTTL, shortDuration(defaultApproveTTL))
	e.Tools = c.toolsMode()
	d := c.maxDepth()
	e.Depth = &d
	e.Guard = firstNonEmpty(c.Guard, "off")
	e.DenyList = firstNonEmpty(c.DenyList, "on")
	ac, kd := c.auditContent(), c.auditKeepDays()
	e.Audit = AuditSettings{Content: &ac, KeepDays: &kd}
	ce, ev := c.chatEnabled(), c.chatEvents()
	e.Chat = ChatSettings{Enabled: &ce, Agent: c.Chat.Agent, Events: &ev}
	e.PriceTTL = firstNonEmpty(c.PriceTTL, shortDuration(defaultPriceTTL))
	zero := 0.0
	if c.DefaultPrice == nil {
		e.DefaultPrice = &Price{In: &zero, Out: &zero}
	}
	y, n := c.yesBand(), c.noBand()
	e.Decide = DecideBands{Yes: &y, No: &n}
	return &e
}

func mapGet(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func mapSet(m *yaml.Node, key string, v *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			if old := m.Content[i+1]; old != v { // the comments written next to the old value stay
				if v.LineComment == "" {
					v.LineComment = old.LineComment
				}
				if v.HeadComment == "" {
					v.HeadComment = old.HeadComment
				}
				if v.FootComment == "" {
					v.FootComment = old.FootComment
				}
			}
			m.Content[i+1] = v
			return
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, v)
}

func mapDel(m *yaml.Node, key string) bool {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content = append(m.Content[:i], m.Content[i+2:]...)
			return true
		}
	}
	return false
}

func ensureMap(m *yaml.Node, key string) (*yaml.Node, error) {
	if n := mapGet(m, key); n != nil {
		if n.Kind == yaml.ScalarNode && (n.Tag == "!!null" || n.Value == "") {
			n.Kind, n.Tag, n.Value, n.Content = yaml.MappingNode, "!!map", "", nil
		}
		if n.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%s is not a mapping", key)
		}
		return n, nil
	}
	n := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	mapSet(m, key, n)
	return n, nil
}

// yamlValue reads a value typed on the command line as a YAML fragment, so 10 is a number,
// 2m a string and [a, b] a list.
func yamlValue(s string) *yaml.Node {
	var n yaml.Node
	if err := yaml.Unmarshal([]byte(s), &n); err == nil && n.Kind == yaml.DocumentNode && len(n.Content) == 1 {
		v := n.Content[0]
		if v.Kind == yaml.ScalarNode || v.Kind == yaml.SequenceNode || v.Kind == yaml.MappingNode {
			return v
		}
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
}

// profileNode encodes a profile into a YAML node.
func profileNode(p *Profile) (*yaml.Node, error) {
	var n yaml.Node
	if err := n.Encode(p); err != nil {
		return nil, err
	}
	return &n, nil
}
