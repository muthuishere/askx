# ToolNexus and JevX: what askx reuses

Inspected 2026-11-26: ~/muthu/gitworkspace/nexus-workspace/toolnexus (main, HEAD d7b61230, golang tag v0.30.0),
~/muthu/gitworkspace/oss-clones/toolnexus (older clone, HEAD 59ba561, release 0.16.0: the main repo is canonical),
~/muthu/gitworkspace/openjevx, the installed jevx CLI and its config shape, ~/muthu/deemwarworkspace/agents/jevx (ops and
labelling workspace; no CLI source there).

## ToolNexus (Go port, package toolnexus)

ToolNexus ships the same library in Go, JS, Python, Java, C#, Elixir, Clojure and Rust. askx uses the Go port, pinned at v0.30.0
from the module proxy (no replace directive). Requires Go 1.23+.

| Need | ToolNexus primitive | File |
|---|---|---|
| Endpoint client | CreateClient(ClientOptions{BaseURL, Style "openai"/"anthropic", Model, APIKey/APIKeyEnv, SystemPrompt, MaxTurns, TimeoutMs, Hooks, RequestParams, Store, OnMetric, StopRecovery}) | golang/client.go:37 |
| Key handling | key sent only to its own host; APIKeyEnv takes the NAME; unknown hosts need an explicit key (askx sends a placeholder for keyless local servers) | client.go:41, README "API key by host" |
| Local models | CreateLocalClient(LocalOptions{Format "" / "openai" / "functiongemma", Prefill, MaxTokens}) | golang/local.go:62 |
| Built-in tools | CreateToolkit(Options{}) turns builtins on by default: bash, read, write, edit, grep, glob, ... with Hints (ReadOnly/Destructive/OpenWorld) | toolkit.go:85, builtin.go:1587 |
| Tool selection | Options.DisableTools (final names), SkillsFilter, DisableSkills, Builtins (bool / BuiltinsConfig) | toolkit.go:15 |
| MCP | Options.McpConfig (path, JSON, or map in mcp.json "mcpServers" format); LoadMcpWithOptions | toolkit.go, mcp.go:822 |
| Skills | Options.SkillsDir; skills are injected into the system prompt and invoked via the skill tool | skill.go:680 |
| Loop + bounds | Run / RunWithHistory / Ask(prompt, tk, id); MaxTurns (default 10); RunResult.Status done / pending / incomplete (Limit "maxTurns") | client.go:922, 487 |
| Permission gates | Hooks.BeforeTool (deny by returning a Result, or rewrite Args), Hooks.AfterTool (observe / redact) | client.go:312 |
| Sessions | ConversationStore; NewFileConversationStore(root) with List/Delete | conversation_store.go:105 |
| Usage | RunResult.Usage (prompt, completion, total, cache tokens), Turns, ToolCalls | client.go:469 |
| Observability | OnMetric(MetricEvent) per llm / tool / run, plus a Prometheus registry (Client.Metrics()) | metrics.go |
| Truncation | StopRecovery continues length-cut replies up to 3 times | client.go:57 |
| Also there, unused | Stream, prompt cache, tool tiers, A2A, ACP, MCP serving, media generation, judge/classifier (Ask/Noul/Policy), compaction | |

Audit: ToolNexus has hooks and metrics but no persisted audit log, so askx writes its own (REQUIREMENTS.md section 6).
There is a CLI (golang/cmd/toolnexus: run, tools) but it is an agent runner, not a JSON completion tool, so askx does not wrap it.

## JevX conventions copied

- Config at ~/.config/jevx/config.json: {"default_profile", "profiles": {NAME: {url, model, style, headers, defaults, note}}, "plugins", "defaults"}.
  askx copies the default_profile + profiles shape and the note field.
- Profile CLI verbs: jevx profile list | add | use | remove | show. askx has the same verbs plus create/edit (add = create alias).
- Credentials: JevX profiles hold header templates such as 'Authorization: Bearer $OPENJEVX_API_KEY' and expand the env var
  at call time. askx keeps only an env var NAME (key_env) and lets ToolNexus build the header.
- Embedded help: jevx skill prints the full guide. askx skill / askx help print embedded text (internal/askx/assets).
- Distribution: openjevx is a Go module with docker/compose and docs/RELEASE_PROCESS.md. askx is a single Go binary; release packaging is TODO.
- Response: jevx answers in compact machine-readable form. askx always returns one JSON line.
