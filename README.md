# askx

One completion request in, one JSON line out. A thin CLI over ToolNexus for small local or approved models.

    go build -o bin/askx ./cmd/askx
    askx profile edit default --base-url http://127.0.0.1:8080/v1 --model local
    askx "summarize in 3 bullets" -f notes.md
    cat log.txt | askx "what failed?"
    askx "write a README for this package" -f main.go -o README.md
    askx help

Requirements: docs/REQUIREMENTS.md. ToolNexus and JevX notes: docs/TOOLNEXUS-NOTES.md. Tests: go test ./...
