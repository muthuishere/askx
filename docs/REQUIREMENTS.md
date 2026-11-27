# ASKX requirements

Source: docs/OWNER-BRIEF.md (2026-11-26), including the OWNER ADDENDUM, which supersedes "plain completion by default".
Status column: DONE = implemented and covered by a test in internal/askx/cli_test.go; PARTIAL; TODO.

## 1. What askx is

askx is to generative/completion models what JevX is to decision models: one request in, the answer out as plain text
(--json for one compact JSON line, --full for everything).
It is a thin CLI over ToolNexus (Go module github.com/muthuishere/toolnexus/golang, v0.30.0). It is not a new tool engine
and not an orchestration service. It is independent of CTX Suite, JevX and host agents; CTX Suite will later call it.

## 2. Acceptance criteria

| # | Requirement | Status | Where |
|---|---|---|---|
| A1 | Fundamental ToolNexus tools (read, write, edit, bash, grep, glob, ...) ON by default; no --with-tools needed | DONE | TestPlainAnswerToolsOnByDefault |
| A2 | Model calls a tool only when needed; a plain question is one completion | DONE (one round trip when the model answers directly) | same test asserts 1 request |
| A3 | --no-tools = completion only | DONE | TestNoTools |
| A4 | Extra MCP servers / skills from profile (mcp_config, skills_dirs) and per call (--with-mcp, --skills-dir), ToolNexus syntax (mcp.json, skill folders) | DONE (wiring); not yet tested with a live MCP server | cli.go |
| A5 | Profile lifecycle: list / show / create / edit / remove / use; --profile per request; default persists; no hand-editing | DONE | TestProfileLifecycle |
| A6 | Profile holds endpoint, model, credential NAME, limits, tool defaults + disable list, MCP, skills, audit settings | DONE | config.go Profile |
| A7 | Ships a default profile and a named one (devin template) | DONE | seedConfig |
| A8 | Never stores or imports premium credentials; key_env rejects key-shaped values | DONE | TestKeyFromEnvNameNeverStored |
| A9 | Safe import of agent MCP/skills config | DONE: askx profile import NAME --from claude\|codex\|devin\|mcp; secrets dropped or turned into ${VAR} refs; model/provider/account settings never read into the profile | TestImportClaude, TestImportCodexToml |
| A10 | CLI settings override; documented precedence: flag > env (ASKX_PROFILE, ASKX_MODEL, ASKX_BASE_URL) > profile > built-in | DONE | TestProfileLifecycle (--model beats profile) |
| A11 | Small local/approved models are the default target (default profile = local OpenAI-compatible server) | DONE | seedConfig |
| A12 | Native tool calls via ToolNexus; structured fallback only if validated | DONE native; fallback: ToolNexus CreateLocalClient Format "functiongemma" exists, not wired (needs validation) | TODO |
| A13 | Text by default: just the answer; --json: {status, answer} / {status, files} / {status, error}, one line on stdout; --full adds profile, model, turns, duration_ms, usage, tool_calls; errors on stderr with exit codes in text mode; diagnostics on stderr | DONE | TestTextDefaultAndJSON, TestFullJSONDetail |
| A14 | Never echo file content; -o writes the answer to a file and returns files | DONE | TestOutFile |
| A15 | Files changed by tools are reported as paths | DONE | TestToolWritesFile |
| A16 | No traces, chain-of-thought or token stats in the normal response; -v sends them to stderr | DONE | |
| A17 | No arbitrary truncation: max_tokens unset unless the profile/flag sets it; StopRecovery continues length-cut replies | DONE | |
| A18 | Meaningful exit codes | DONE | see section 4 |
| A19 | stdin and file input | DONE | TestStdinAndFileInput, TestStdinOnly |
| A20 | Optional session id / resume | DONE (ToolNexus FileConversationStore) | TestSessionResume |
| A21 | Own auditor, separate from the response, with a CLI | DONE | TestAuditCLI |
| A22 | Audit: no secrets, no content by default; content opt-in; retention configurable | DONE | TestAuditContentOptIn |
| A23 | Bounded loops, explicit permissions | DONE: max_turns; permissions block (bash allow/deny, workdir, destructive-command deny-list, profile deny regexes); --no-bash; every tool call and bash command audited | TestMaxTurnsIncomplete, TestWriteOutsideCwdDenied, TestDenyPatterns, TestBashRunsAndIsAudited, TestDestructiveBashDenied, TestProfileDenyCommand, TestNoBash, TestWorkdir |
| A24 | Reusable skill and embedded LLM help | DONE: skills/askx/SKILL.md (npx skills add path) = embedded copy; askx skill, askx install/uninstall, askx help [topic] | TestInstallSkill, TestSkillCopiesMatch, TestHelpTopics |
| A27 | Packaging per the CLI publish standard | PARTIAL: Taskfile (build/test/check/install/release:snapshot), .goreleaser.yaml (5 targets, Homebrew cask with skip_upload, release disabled), scripts/install.sh, scripts/install-skill.sh. No publishing: the repo is private, and the tap owner is an open question | task check, goreleaser check |
| A25 | Tests against a mock local endpoint and the real ToolNexus | DONE: httptest OpenAI-compatible mock, real ToolNexus toolkit and loop | cli_test.go |
| A26 | No company data, no secrets, no private endpoints; repo local and private, no push | DONE | |

## 3. Response schema

    {"status":"ok","answer":"..."}
    {"status":"ok","files":["out/doc.md"]}
    {"status":"ok","answer":"renamed Foo to Bar","files":["src/foo.go"]}   tools changed files and the model said one line
    {"status":"error","error":"..."}                                       may also carry files already changed
    {"status":"error","error":"policy denied: <reason>","denied":[{"tool":"bash","reason":"..."}]}   exit 6; files changed before the denial are listed too
    "session":"ID" is echoed only when --session was passed.

## 4. Exit codes

0 ok · 1 model, endpoint or tool runtime error · 2 usage (bad flag, no input) · 3 config/profile (missing profile, missing
base_url/model, key env not set, bad MCP path) · 4 a limit stopped the run before an answer (max turns) · 5 file I/O · 6 a permission policy denied a tool call.

Policy denials (CEO ruling 2026-11-26): any denial during a run aborts the ToolNexus run from the BeforeTool hook and the
response is {"status":"error","error":"policy denied: <reasons>","denied":[{tool,reason}]} with exit 6. Never status ok,
never the model's paraphrase as the answer. The denial stays in the audit (decision deny, status error, exit 6).
Tests: TestDestructiveBashDenied, TestWriteOutsideCwdDenied, TestProfileDenyCommand, TestDenialAfterWriteKeepsFiles.

## 5. Permissions (decided 2026-11-26: bash ON by default)

Profile block `permissions`: {bash: allow|deny, workdir, deny_commands: [regex], no_default_deny}. CLI: --no-bash, --workdir.

- bash is offered by default. `bash: deny` or --no-bash removes bash, bash_output and kill_shell from the toolkit.
- workdir (default: where askx runs) is the process directory for the run; write/edit/notebook_edit outside it are refused
  in a ToolNexus BeforeTool hook unless allow_outside_cwd is true.
- Before bash runs, the command is checked against the built-in deny-list (rm -rf on / or ~, sudo/doas/su in command
  position, network-to-shell pipes, sh $(curl ...), mkfs, dd of=/dev/, > /dev/disk, fork bomb, recursive chmod/chown on /,
  shutdown/reboot/halt/poweroff) plus the profile's regexes. A match stops the run with exit 6 (section 4); nothing runs.
- The deny-list is a guard against obvious accidents, NOT a sandbox: through bash a model can still read, change or delete
  any file the user can, inside OR outside the workdir. Workdir confinement applies to the file tools only. Run untrusted
  work with --no-bash or in a container.
- Every tool call is audited with its decision; bash commands are stored with obvious secrets redacted (Bearer tokens,
  NAME_KEY=value, --token value, sk-/ghp_/AKIA-style tokens), cut at 1000 characters.
- A tool that asks for human input (ToolNexus §10 pending) ends the run with an error: askx is non-interactive.

### Review fixes (review of fb836af, 2026-11-26)

1. File confinement covers EVERY destructive tool: write, edit, multiedit, apply_patch, notebook_edit, and any tool ToolNexus
   hints Destructive. Paths come from the usual path arguments and from apply_patch patch text (Add/Update/Delete File,
   Move to). apply_patch changes are tracked in files. (TestApplyPatchOutsideWorkdirDenied, TestApplyPatchInsideTracked)
2. Real paths: askx resolves symlinks of the longest existing prefix before checking, and ToolNexus runs with
   BuiltinsConfig{BaseDir: workdir, ConfineToBaseDir: true} as a second layer (off only with allow_outside_cwd).
   (TestSymlinkEscapeDenied)
3. Import replaces every credential VALUE with a ${VAR} ref and reports it under "replaced" and "env_needed": arg values
   (after a secret-named flag, --flag=value, URL passwords, token-shaped or high-entropy values), env values (secret names
   incl. *_PAT, DSN, or secret-looking values such as DATABASE_URL with a password), URL passwords and secret query params,
   and header values. askx expands ${VAR} in command, args, env, url and cwd from its own environment when it loads the
   mcp config (ToolNexus expands headers). (TestImportScrubsCredentialValues)
4. Deny-list hardened: rm -rf ~/ and $HOME forms, --recursive --force, cd / or ~ then rm on . or *, bash -c / sh -c / eval
   wrappers (commands are checked raw and unquoted), /usr/bin/sudo, command sudo, \sudo, env/VAR=x sudo, base64 | sh and
   any pipe into a shell or interpreter, download-then-execute, find / or ~ with -delete or -exec rm, rm -rf on system dirs.
   The help and the skill say NOT a sandbox. (TestDenyListReviewCases, TestNotASandboxStated)
5. Tool error text in the audit is redacted like commands. (TestToolErrorRedactedInAudit)
6. A secret-looking --key-env on ask (or in a profile) is refused with exit 2 / 3 and never echoed. (TestSecretKeyEnvOnAskRefused)

Each test was checked to fail on fb836af and pass after the fix.

Re-review of f9e0772: a dangling symlink (workdir g.txt -> /outside/g.txt, target missing) escaped, because path
resolution used EvalSymlinks, which fails on a missing target, and then judged the link's own location (ToolNexus
canonicalPath has the same gap). realPath now walks components with Lstat and follows each link with Readlink even when the
target is missing; loops and unreadable links resolve to an impossible path and are denied. Import also replaces values that
carry key=value secrets (Password=, pwd=, token=, api_key=, ...) under non-secret names.
(TestDanglingSymlinkDenied, TestImportScrubsEmbeddedKeyValueSecrets)

## 6. Auditor design (as built)

- One JSONL record per request at $ASKX_HOME/audit/YYYY-MM-DD.jsonl (0600, dir 0700), written after the response is decided.
- Fields: ts, request_id, session_id, profile, model, endpoint (scheme://host only, never path or query), tools_enabled,
  duration_ms, status, exit, turns, usage (token counts), tool_calls [{name, ok, decision allow|deny, reason, path, error
  first line}], files, error. prompt/answer only when the profile sets audit.log_content.
- Tool arguments and tool output are never recorded, only the path argument. Keys are never in process args, config or audit.
- Retention: audit.retention_days prunes older day files on each write. audit.disabled turns it off per profile.
- CLI: askx audit list [-n N], askx audit show REQUEST_ID|SESSION_ID, askx audit path.
- Built on ToolNexus Hooks.BeforeTool / AfterTool and RunResult (Usage, Turns, Status). ToolNexus has no persistent audit log of
  its own (see TOOLNEXUS-NOTES.md); OnMetric is a candidate for timings per LLM call later.

## 7. Configuration

$ASKX_HOME (default $XDG_CONFIG_HOME/askx or ~/.config/askx): profiles.yaml (0600, the store of record; a legacy
config.json is renamed config.json.migrated on first yaml save), mcp/, sessions/, audit/. Shape follows JevX:
{"default_profile": "...", "profiles": {NAME: {...}}}. Each profile: endpoint (or base_url), style, model, token
(raw value or ${VAR} reference; shown redacted) or key_env, mcp_config, skills_dirs. ${VAR} resolves from the process
env, then $ASKX_HOME/.env, then ~/.env; paths expand the same way. Credentials: run under sec, e.g.
`sec run MY_KEY -- askx -p hosted "..."`.

## 8. Import design

`askx profile import NAME --from claude|codex|devin|mcp [--path FILE] [--skills=false] [--dry-run]`
- Sources: Claude ~/.claude.json (top-level mcpServers), Codex ~/.codex/config.toml ([mcp_servers.*]), Devin
  ~/.config/devin/config.json (mcpServers), or any mcp.json. Skills: ~/.claude/skills, ~/.codex/skills, ~/.config/devin/skills.
- Only the server map is read. Model, provider, OAuth account, API keys and hooks are ignored.
- env entries whose NAME looks secret (KEY, TOKEN, SECRET, PASSWORD, AUTH, CREDENTIAL, COOKIE, SESSION) are dropped; ToolNexus
  starts stdio servers with askx's environment, so exporting them (sec run NAME -- askx ...) is enough.
- Header values that look secret become ${ASKX_MCP_<SERVER>_<HEADER>} (ToolNexus expands ${VAR} in headers); existing
  ${VAR} references and Codex bearer_token_env_var are kept as references.
- Output: $ASKX_HOME/mcp/NAME.json (0600) + the profile's mcp_config and skills_dirs; a new profile copies the default
  profile's endpoint. The JSON report lists servers, skills_dirs, dropped, env_needed, skipped.

## 9. Not yet done

- functiongemma structured fallback (ToolNexus CreateLocalClient Format "functiongemma"): held back on purpose until it can be
  validated by tests against a real small model; not wired.
- Anthropic-style profiles go through ToolNexus untested by askx's own suite.
- Publishing: GitHub release, Homebrew tap (owner to name the tap account), npm/scoop, blog post, demo video. Blocked on the
  owner's approval to make the repo public.
- Session list/delete commands (ToolNexus FileConversationStore has List/Delete).

Hardening after the dcbde45 PASS: writes to a regular file with more than one hard link are denied (exit 6; not checked on Windows), and import also scrubs the colon form (token:x, password: x). (TestHardlinkWriteDenied, TestImportScrubsColonSecrets)
