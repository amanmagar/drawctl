## Summary

<!-- Briefly describe what changed and why. -->

## Linked Issue

Closes #<!-- issue number -->

## Type of Change

- [ ] `feat` (new feature)
- [ ] `fix` (bug fix)
- [ ] `docs` (documentation / templates)
- [ ] `ci` (GitHub Actions / GoReleaser / tooling)
- [ ] `refactor` / `test` (internal restructuring or tests)

## Checklist

- [ ] PR title follows Conventional Commits (`feat:`, `fix:`, `docs:`, `ci:`, etc.)
- [ ] `go vet ./...` passes cleanly
- [ ] `go test -race -shuffle=on -count=1 ./...` passes
- [ ] Updated `docs/commands.md` / `docs/usage.md` (if CLI flags, config, or behavior changed)
- [ ] Re-rendered `docs/architecture.{drawio,drawio.svg}` and confirmed `drawctl check docs/architecture.drawio.svg --repo . --strict` exits `0` (if entrypoints or packages changed)
- [ ] Verified no secrets, API keys, or machine-local absolute paths appear in code, fixtures, or rendered artifacts
