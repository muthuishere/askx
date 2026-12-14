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
`opencode-acp`, `freehand-acp`, `codex-cli`, `gemini-cli`, `muse-cli`, `openai`, `anthropic`. The old spellings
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

- askx init and askx profile sync add a profile for each installed agent CLI (devin, freehand, opencode, claude, copilot, gemini, codex, muse, grok), and claude-cli-haiku, claude-cli-sonnet and claude-cli-opus when Claude Code is there. New profiles carry managed: auto.
- askx profile sync --prune removes only managed: auto profiles whose binary is gone; profiles you wrote are never touched.
- Codex uses the cli preset codex (codex exec, read-only sandbox, prompt on stdin), because codex-acp is broken upstream.
- Annotate a profile (--description, --category, --when-to-use) and askx install --subagents exports it as a subagent for other agents.

## Harness modes: standard, Freehand, CodeMode

Every profile picks who supplies the built-in tools with `coretools` (profile field, `askx profile create/edit --coretools`, or per call `askx --coretools MODE`; the flag wins). All three modes come from the released ToolNexus Go v0.32.0; askx does not reimplement them. askx policy, permissions, budgets and audit apply to all of them. `--no-tools` drops the harness too.

| mode | what the model gets | choose it when |
|---|---|---|
| `toolnexus` (default) | the normal toolkit: read, write, edit, bash, grep, glob, plus MCP and skills | everyday tasks; the safest default; works on weaker models |
| `freehand` | one `bash` tool plus a history-prune tool, MCP and skills kept; the model manages its own context | shell-centric work and long sessions; strong models |
| `codemode` | one REPL tool: the model writes JavaScript (`ops.name(args)`, `print()`) that calls the tools; needs node >= 18 or bun | many dependent tool calls in one turn, loops and filtering over tool output |
| `raw` | no tools | pure analysis (same as `--no-tools`) |
| `native` | the external CLI's own agent (cli styles only); askx policy and audit do not cover it | you want Codex/Claude/Devin to do the work itself |

Native CLI abilities (a CLI's own tools, sandbox, memory) are the external program's, not ToolNexus's. Harness modes work on any style, including `cli` and `acp` profiles, because askx runs the tools. Unsupported combinations fail with a config error (exit 3): `native` on a non-cli style, `freehand`/`codemode` on a style file with `tools: none`, codemode without node or bun.

```sh
askx -p devin-cli-grpc --coretools freehand "find the largest file under src and tell me its size"
askx -p devin-cli-grpc --coretools codemode --with-mcp mcp.json "call every tool and summarize"
askx profile create reviewer --style codex-cli --coretools freehand --soul souls/reviewer.md
askx profile sync            # add profiles for installed agent CLIs
```

## A profile name is a command

`askx NAME "..."` is `askx -p NAME "..."`. Built-in commands (`profile`, `models`, ...) win over a profile of the same
name, and `default` is left alone so an unquoted prompt can start with that word. Roles work the same way: see
[ROLES.md](ROLES.md).

## muse-cli: Meta's Muse Code

`muse-cli` runs `muse exec` with your installed Muse skills turned off for that run, which saves about 14k input tokens a
call. Tokens in the answer are Muse's own count. Without `coretools: native`, Muse's shell, write and web tools are off and
askx runs the tools, as with the other CLIs.

With `coretools: native` any cli style gets your soul and prompt as plain text and its answer is returned as is.

### commands: one narrow tool instead of a shell

A native `muse-cli` profile can list `commands`. Muse sees each one as a tool with a single `query`:

```yaml
commands:
  - name: facebook_search
    description: Search Facebook posts. Give 2 to 4 plain words.
    run:                                   # in order, no shell; the last output goes back to the model
      - [chrome-agent, goto, 'https://www.facebook.com/search/posts?q={{query_url}}']
      - [chrome-agent, recipe, 'generic:page-text', '{}', csp]
    env: {CHROME_AGENT_ID: askx}           # names and ids, not secrets
    timeout_ms: 120000
```

`{{query}}` is the text as one argument and `{{query_url}}` is the same text URL-encoded. The program name is fixed. These
commands run outside askx policy and audit, so list only read-only ones. Muse loads such tools only in a trusted folder, so
askx runs it in an empty temporary folder; a profile with `commands` cannot see the files where you are.

### Example: muse-search

`examples/muse-search/` has a profile and a soul that search public Threads and Instagram posts, and Facebook through the
chrome-agent browser only when it is needed:

```sh
askx muse-search "any calls for speakers somewhere?"
askx muse-search "conference calls for speakers on facebook"
```
