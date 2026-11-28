# askx

One completion request in, the answer out (plain text; `--json` for one JSON line). A thin CLI over ToolNexus for
small local or approved models. Profiles live in `~/.config/askx/profiles.yaml`: endpoint, style, model, token
(raw or `${VAR}`) or key_env, an mcp settings json and skills paths.
Fundamental tools (read, write, edit, bash, grep, glob) are on by default, behind a permission policy and an audit log.

    scripts/install.sh                      # go install + agent skill (or: task install)
    askx init && askx doctor                # auto-discover Ollama, CLIs, API keys & check health
    askx profile edit default --base-url http://127.0.0.1:8080/v1 --model local --token '${MY_TOKEN}'
    askx "summarize in 3 bullets" -f notes.md          # plain text answer
    askx --json "summarize in 3 bullets" -f notes.md   # {"status":"ok","answer":"..."}
    askx --full "rename Foo to Bar in src/foo.go"      # JSON with tool calls, usage, timing
    askx --schema '{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}' "check"
    cat log.txt | askx "what failed?"
    askx "write a README for this package" -f main.go -o README.md
    askx profile import mine --from claude --dry-run
    askx help [output|tools|permissions|profiles|import|audit|exit]

## Go Library

`askx` is also an importable Go library (`go get github.com/muthuishere/askx`) for creating `profiles.yaml`, running `Init`/`Doctor`, and executing requests with host tools, MCP, skills, schemas, policy guardrails, and audit logs:

```go
import "github.com/muthuishere/askx"

cfg, _ := askx.LoadConfig("")
cfg.Profiles["local"] = &askx.Profile{BaseURL: "http://127.0.0.1:11434/v1", Style: "openai", Model: "qwen3.5:4b"}
_ = askx.SaveConfig("", cfg)

res, err := askx.Ask(ctx, askx.Request{
    Profile: "local",
    Prompt:  "Summarize README.md",
    Schema:  `{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"]}`,
})
```

See `examples/library/main.go`.

Agent skill: skills/askx/SKILL.md (askx install puts it in each detected agent).
Requirements: docs/REQUIREMENTS.md. ToolNexus and JevX notes: docs/TOOLNEXUS-NOTES.md.
Gate: task check. Local release build: task release:snapshot (nothing is published).
