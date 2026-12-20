# kiosksync

Read `~/git/ai_skills/go-conventions/SKILL.md` before editing Go code or tests.

## Required checks

- CI enforces **100.0% statement coverage** in all non-`cmd` packages (`./internal/...`).
- Before opening or updating a PR, run the full check list from `go-conventions/SKILL.md` (`go test -race -coverprofile=...`, `go vet ./...`, `gofmt -l .`, `golangci-lint`, `dowhaus-lint`, `gopls check`).
