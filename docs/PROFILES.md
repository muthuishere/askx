# Profiles: styles, soul, coretools

Files under `~/.config/askx/` (or `$ASKX_HOME`):

```
profiles.yaml   profiles; hold env var NAMES only
styles/*.yaml   user connection files (built-ins live in the binary)
souls/*.md      system prompts shared by profiles
.env            values
```

## style

Built-in names: `devin-grpc`, `devin-acp`, `devin-cli`, `claude-acp`, `claude-cli`, `copilot-acp`, `copilot-cli`,
`opencode-acp`, `freehand-acp`, `codex-cli`, `gemini-cli`, `openai`, `anthropic`. The old spellings
(`devin`, `acp` + `preset`, `cli` + `preset`) stay as aliases; an explicit `preset` wins over the alias.

### User style files

`styles/mytool.yaml` (loaded only from the askx home, never from a repo or cwd; may not reuse a built-in name):

```yaml
name: mytool
command: mytool
args: ["-p", "{{prompt}}", "--model", "{{model}}"]
stdin: false          # true = prompt on stdin
output: text          # text | json (json_path is parsed but not applied yet)
tools: contract       # native | contract | none
env: [MYTOOL_API_KEY] # env var names copied to the child
timeout_ms: 120000
```

`tools: none` makes the profile `coretools: raw`; combining it with `freehand` or `codemode` is an error.

## soul

`soul: souls/engineer.md` (relative to the askx home, or absolute). Optional `---` frontmatter is stripped; the body is the
system prompt. Setting both `soul` and `system_prompt` is an error. `askx profile create/edit --soul PATH`.

## coretools

| value | meaning |
|---|---|
| `toolnexus` (default) | the ToolNexus toolkit |
| `freehand` | the ToolNexus freehand harness over the same client and toolkit; MCP and skills stay callable |
| `codemode` | the ToolNexus codemode harness (node or bun runtime); inner calls go through askx hooks so policy and audit apply |
| `raw` | no tools (same as `--no-tools`) |
| `native` | the provider's own agent; cli styles only; askx policy and audit do not cover it |

`askx doctor` lists the registered harnesses and warns about `native`. `coretools` is set with `askx profile create/edit --coretools`.
The seam to ToolNexus is the `CoreToolsService` interface in `internal/askx/coretools.go`.

## Discovery and sync

- askx init and askx profile sync add a profile for each installed agent CLI (devin, freehand, opencode, claude, copilot, gemini, codex, grok). New profiles carry managed: auto.
- askx profile sync --prune removes only managed: auto profiles whose binary is gone; profiles you wrote are never touched.
- Codex uses the cli preset codex (codex exec, read-only sandbox, prompt on stdin), because codex-acp is broken upstream.
- Annotate a profile (--description, --category, --when-to-use) and askx install --subagents exports it as a subagent for other agents.
