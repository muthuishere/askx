// Package askx provides a Go library API for running completion and tool-using
// requests across OpenAI/Anthropic HTTP endpoints, ToolNexus ACP agents, and
// custom CLI adapters — with host-owned tools, MCP servers, skills, permission
// guardrails, validated JSON Schema output, and audit logging.
package askx

import (
	"context"

	iaskx "github.com/muthuishere/askx/internal/askx"
)

// Exit codes matching the askx CLI.
const (
	ExitOK         = iaskx.ExitOK
	ExitError      = iaskx.ExitError
	ExitUsage      = iaskx.ExitUsage
	ExitConfig     = iaskx.ExitConfig
	ExitIncomplete = iaskx.ExitIncomplete
	ExitIO         = iaskx.ExitIO
	ExitDenied     = iaskx.ExitDenied
)

// Sentinel errors returned by library functions.
var (
	ErrPolicyDenied = iaskx.ErrPolicyDenied
	ErrConfig       = iaskx.ErrConfig
	ErrIncomplete   = iaskx.ErrIncomplete
	ErrIO           = iaskx.ErrIO
	ErrUsage        = iaskx.ErrUsage
)

// Core configuration, request, and result types.
type (
	Config            = iaskx.Config
	Profile           = iaskx.Profile
	Permissions       = iaskx.Permissions
	Audit             = iaskx.Audit
	ToolEvent         = iaskx.ToolEvent
	FallbackAttempt   = iaskx.FallbackAttempt
	Record            = iaskx.Record
	Denial            = iaskx.Denial
	PolicyDeniedError = iaskx.PolicyDeniedError
	Request           = iaskx.Request
	Result            = iaskx.Result
	StreamEvent       = iaskx.StreamEvent
	SessionInfo       = iaskx.SessionInfo
	InitOptions       = iaskx.InitOptions
	InitResult        = iaskx.InitResult
	DoctorOptions     = iaskx.DoctorOptions
	DoctorResult      = iaskx.DoctorResult
	DoctorCheck       = iaskx.DoctorCheck
	Template          = iaskx.Template
	TemplateInfo      = iaskx.TemplateInfo
	CatalogEntry      = iaskx.CatalogEntry
	WarmOptions       = iaskx.WarmOptions
	WarmStatus        = iaskx.WarmStatus
	WarmSessionInfo   = iaskx.WarmSessionInfo
	WarmStopResult    = iaskx.WarmStopResult
	WarmServer        = iaskx.WarmServer
)

// DefaultHome returns the default askx config directory ($ASKX_HOME,
// $XDG_CONFIG_HOME/askx, or ~/.config/askx).
func DefaultHome(env func(string) string) string { return iaskx.DefaultHome(env) }

// LoadConfig loads profiles.yaml (or migrates config.json / returns seed defaults).
func LoadConfig(homeDir string) (*Config, error) { return iaskx.LoadConfigFile(homeDir) }

// SaveConfig writes profiles.yaml with 0600 permissions.
func SaveConfig(homeDir string, cfg *Config) error { return iaskx.SaveConfigFile(homeDir, cfg) }

// Init auto-discovers local OpenAI-compatible servers, installed agent CLIs,
// and standard API key env vars and writes them into profiles.yaml.
func Init(ctx context.Context, opts InitOptions) (*InitResult, error) {
	return iaskx.RunInitLib(ctx, opts)
}

// Doctor checks every configured profile for reachability, binaries, env vars,
// MCP config, and skills directories.
func Doctor(ctx context.Context, opts DoctorOptions) (*DoctorResult, error) {
	return iaskx.RunDoctorLib(ctx, opts)
}

// Ask executes one completion/agent request using the configured profile,
// host-owned tools/MCP/skills, permission policy, optional JSON Schema
// validation, and audit logging. Safe for concurrent use.
func Ask(ctx context.Context, req Request) (*Result, error) {
	return iaskx.Execute(ctx, req)
}

// AskStream executes one streaming request, invoking onEvent for each
// incremental event (text, tool_call, tool_result, denied) and a final
// done or error event, while still returning the complete Result.
// Safe for concurrent use.
func AskStream(ctx context.Context, req Request, onEvent func(StreamEvent)) (*Result, error) {
	req.OnEvent = onEvent
	return iaskx.Execute(ctx, req)
}

// ListSessions lists stored conversation sessions in homeDir.
func ListSessions(homeDir string, includeCount bool) ([]SessionInfo, error) {
	return iaskx.ListSessions(homeDir, includeCount)
}

// DeleteSession deletes a stored conversation session by id (idempotent).
func DeleteSession(homeDir, id string) error {
	return iaskx.DeleteSession(homeDir, id)
}

// ReadAudit returns all audit records stored under homeDir.
func ReadAudit(homeDir string) ([]Record, error) {
	return iaskx.ReadAuditRecords(homeDir)
}

// ListTemplates returns metadata for all named prompt templates under homeDir.
func ListTemplates(homeDir string) ([]TemplateInfo, error) {
	return iaskx.ListTemplates(homeDir)
}

// LoadTemplate loads a named prompt template from $ASKX_HOME/templates/<name>.md.
func LoadTemplate(homeDir, name string) (*Template, error) {
	return iaskx.LoadTemplate(homeDir, name)
}

// Catalog returns all configured profiles and templates with their routing
// metadata (category, description, when_to_use, tags), optionally filtered by
// category.
func Catalog(homeDir, category string) ([]CatalogEntry, error) {
	return iaskx.BuildCatalog(homeDir, category)
}

// RenderSubagentSkill renders a standard SKILL.md document for a single
// configured profile subagent.
func RenderSubagentSkill(name string, p *Profile) string {
	return iaskx.RenderSubagentSkill(name, p)
}

// RenderTemplateSkill renders a standard SKILL.md document for a single named
// prompt template.
func RenderTemplateSkill(t *Template) string {
	return iaskx.RenderTemplateSkill(t)
}

// RenderClaudeAgent renders a native Claude Code subagent (.md) for a profile.
func RenderClaudeAgent(name string, p *Profile) string {
	return iaskx.RenderClaudeAgent(name, p)
}

// RenderCodexAgent renders a native Codex CLI subagent (.toml) for a profile.
func RenderCodexAgent(name string, p *Profile) string {
	return iaskx.RenderCodexAgent(name, p)
}

// RenderOpenCodeAgent renders a native OpenCode subagent (.md) for a profile.
func RenderOpenCodeAgent(name string, p *Profile) string {
	return iaskx.RenderOpenCodeAgent(name, p)
}

// StartWarmServer starts a local per-ASKX_HOME warm daemon in-process.
func StartWarmServer(ctx context.Context, opts WarmOptions) (*WarmServer, error) {
	return iaskx.StartWarmServer(ctx, opts)
}

// WarmStart ensures a background warm daemon is running for opts.Home.
func WarmStart(ctx context.Context, opts WarmOptions) (*WarmStatus, error) {
	return iaskx.WarmStartLib(ctx, opts)
}

// GetWarmStatus returns the live status of the warm daemon for homeDir.
func GetWarmStatus(ctx context.Context, homeDir string) (*WarmStatus, error) {
	return iaskx.WarmStatusLib(ctx, homeDir)
}

// WarmStop stops the warm daemon for homeDir and cleans up its child processes.
func WarmStop(ctx context.Context, homeDir string) (*WarmStopResult, error) {
	return iaskx.WarmStopLib(ctx, homeDir)
}
