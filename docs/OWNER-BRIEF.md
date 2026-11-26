# ASKX — owner brief (2026-11-26)

These are the owner's agreed requirements. Treat them as the source of truth.

## What it is
ASKX is a lightweight, standalone completion CLI built directly on the existing ToolNexus. It is NOT a new tool engine and NOT an orchestration service.

## Behaviour
- **Default:** a plain model completion, with no tools.
- **`--with-tools`:**
  - activates ToolNexus's fundamental tools (read, write, edit, bash, search, ...);
  - adds the MCP servers and skill directories that the profile configures;
  - runs through ToolNexus's existing tool discovery and execution;
  - loops are bounded and permissions are explicit.
- **Named profiles** configure:
  - approved small/local or hosted completion endpoints;
  - the model;
  - credentials (sec / env NAMES only, never values);
  - limits, permitted tools, skills and MCP servers;
  - optionally, compatible Devin / Claude / Codex configurations.
  - Never silently import a premium model, and never bypass permissions.
- **Inputs and outputs:**
  - optional session IDs and resume;
  - file and stdin inputs;
  - direct-to-file generation and editing, with a concise status line;
  - short, natural answers by default, never cut off arbitrarily;
  - normal query, summarization and transformation use.

## Auditor (its own)
- Record model usage, tool activity, changed files, errors and policy decisions.
- Protect secrets. Logging the content itself is opt-in.
- Check ToolNexus's existing audit primitives and reuse them where they fit.
- Document the auditor's exact design. Don't assume it.

## Conventions to review first
- **JevX:** profiles, credential handling, distribution, its skill, embedded LLM help, audit.
  - Repos: ~/muthu/gitworkspace/openjevx and ~/muthu/deemwarworkspace/agents/jevx.
- **ToolNexus:**
  - ~/muthu/gitworkspace/nexus-workspace/toolnexus (main);
  - ~/muthu/gitworkspace/oss-clones/toolnexus.

## Boundaries
- Independent of CTX Suite, JevX and host agents. Later, CTX Suite will call ASKX for delegated generation and input summarization. Do NOT build CTX Suite here.
- No employer-specific material, no secrets, no private endpoints.
- Standing rules:
  - no Claude/Anthropic attribution;
  - no Co-authored-by;
  - secrets only through `sec`;
  - this repo stays LOCAL and PRIVATE until the owner explicitly approves publishing it. Do not create a GitHub repo and do not push.

## Order of work
1. Document the agreed requirements (docs/REQUIREMENTS.md) and inspect ToolNexus's capabilities (docs/TOOLNEXUS-NOTES.md).
2. Implement and test the minimal CLI: plain completion from one profile, with stdin/file input and output to a file.
3. Expand: --with-tools, profiles, sessions, the auditor.

---

# OWNER ADDENDUM (2026-11-26). This SUPERSEDES the earlier "plain completion by default".

ASKX is to generative/completion models what JevX is to decision models. ToolNexus is the reusable base, not a separate tool engine. Reuse JevX and ToolNexus primitives: profiles, CLI conventions, skills, audit, packaging.

The owner wants these treated as ACCEPTANCE CRITERIA, not ideas.

## 1. Fundamental tools are ON BY DEFAULT
- Read, write, edit, bash, search and the rest are available by default, subject to permissions and what the model can do.
- The model calls a tool only when it needs to. A plain question is answered in one completion when possible.
- An optional `--no-tools` (completion-only) mode may exist. `--with-tools` must NOT be needed for the fundamental tools.
- Extra MCP servers and skills come from the profile and/or per-call switches, e.g. `--with-mcp` and `--skills-dir`, with syntax aligned to ToolNexus.

## 2. Full CLI profile lifecycle
- **Commands:** list / show / create / edit / remove / use (set-default). `--profile` picks one per request, the default persists, and the active model and config can be inspected. Nobody edits config files by hand.
- **A profile holds:**
  - the completion endpoint and model;
  - approved credential references (sec / env NAMES only);
  - limits;
  - default tool settings and allowlists;
  - MCP servers and skill directories;
  - optional session and auditor settings.
- Ship a simple `default` profile, plus named ones (e.g. `devin`).
- Reuse ToolNexus config. Safely import compatible agent MCP and skills config, but NEVER premium model credentials or authorization.
- Settings passed on the command line work too. Document the precedence explicitly.

## 3. Models
- Small approved internal or local completion models are the default target. Standard completion/chat API adapters as needed.
- Use native tool calls where the model supports them. A bounded structured fallback only if it's validated.
- No unnecessary tool definitions or calls.

## 4. JSON RESPONSE BY DEFAULT
Concise, clean, machine-readable, with a stable schema:
- `{"status":"ok","answer":"..."}`
- `{"status":"ok","files":["src/Foo.cs"]}`: never echo file content
- `{"status":"error","error":"..."}`: concise and actionable

Rules:
- No explanations, chain-of-thought, tool traces or token stats in a normal response.
- No lossy truncation. Critical errors and requested data are kept.
- JSON goes to stdout and diagnostics to stderr. Verbose and audit views are separate.
- Meaningful exit codes.
- stdin/file input, direct-to-file output, optional session ID / resume, and short output instructions.

## 5. Its own auditor (separate from the response)
- **Records:**
  - request and session ids;
  - model and profile;
  - timing;
  - tool calls and their outcomes;
  - changed files and permissions;
  - errors.
- No secrets or content by default. Approved retention is configurable.
- A CLI to inspect the audit. Reuse ToolNexus/JevX infrastructure where possible.

## 6. Other rules
- Independent of CTX Suite and host agents.
- A reusable skill and embedded LLM help, like JevX.
- Test against a MOCK local endpoint and the existing ToolNexus.
- No hardcoded company data and no private details.
- Deliver a detailed requirements document, the real CLI and tests.
