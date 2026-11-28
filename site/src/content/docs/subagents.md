---
title: Reusable subagent skills
description: Annotate askx profiles with category and when_to_use metadata and install them as standard SKILL.md subagents for any coding agent.
---

Small, focused `askx` profiles (like a local Ollama log-triage model, a cheap Haiku PR-diff summarizer, or a schema-enforced SQL reviewer) are most useful when your main coding agent knows **when** to delegate to them.

## 1. Annotate profiles or templates

Add `category`, `description`, `when_to_use`, and `tags` to any profile in `~/.config/askx/profiles.yaml` (or frontmatter in `~/.config/askx/templates/*.md`):

```yaml
profiles:
  log-triage:
    endpoint: http://127.0.0.1:11434/v1
    style: openai
    model: qwen3.5:4b
    category: ops
    description: Triage build and test logs into root cause and fix
    when_to_use: When a CI or test log exceeds 200 lines and needs quick root-cause extraction
    tags: [logs, ci, cheap]
```

## 2. Browse the catalog

```bash
# Human-readable grouped by category
askx catalog

# Filter by category or emit JSON for orchestrators
askx catalog --category ops --json
```

## 3. Export or install as standard `SKILL.md` subagents

Every annotated profile can be rendered as a standalone Agent Skill (`SKILL.md`) with clean frontmatter (`name: askx-<profile>`, `description`, category, `when_to_use`, tags) and copy-paste invocation commands:

```bash
# Preview the generated SKILL.md for one profile or template
askx skill --profile log-triage
askx skill --template pr-summary

# Install askx + one SKILL.md per annotated profile into Claude, Codex, Devin & ~/.agents/skills
askx install --subagents

# Clean removal
askx uninstall --subagents
```

Once installed, Claude Code, Codex, Devin, and any agent reading `~/.agents/skills` sees `askx-log-triage` alongside your other skills and delegates matching work automatically.
