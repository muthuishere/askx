# askx

One completion request in, one JSON line out. A thin CLI over ToolNexus for small local or approved models.
Fundamental tools (read, write, edit, bash, grep, glob) are on by default, behind a permission policy and an audit log.

    scripts/install.sh                      # go install + agent skill (or: task install)
    askx profile edit default --base-url http://127.0.0.1:8080/v1 --model local
    askx "summarize in 3 bullets" -f notes.md
    cat log.txt | askx "what failed?"
    askx "write a README for this package" -f main.go -o README.md
    askx profile import mine --from claude --dry-run
    askx help [output|tools|permissions|profiles|import|audit|exit]

Agent skill: skills/askx/SKILL.md (askx install puts it in each detected agent).
Requirements: docs/REQUIREMENTS.md. ToolNexus and JevX notes: docs/TOOLNEXUS-NOTES.md.
Gate: task check. Local release build: task release:snapshot (nothing is published).
