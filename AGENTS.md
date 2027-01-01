# Repository Agent Steering Rules

## Git & Pull Request Workflow (`main` Is Strictly Protected)

1. Start every change from a tracked GitHub issue (`gh issue list -R amanmagar/drawctl` or `gh issue create`).
2. Create a dedicated branch from `origin/main` named `<type>/<issue>-<slug>` (for example `feat/7-azapi-icons`, `fix/11-ci-failures`, `docs/6-issue-pr-templates`, `ci/10-homebrew-tap`).
3. **Hard guardrail — never commit to `main` and never `git push` to `main` (`refs/heads/main`) under any circumstance**, including typos, hotfixes, or docs. Never pass `--no-verify` to bypass `.githooks/pre-push`, and never weaken or delete GitHub branch protection or repository rulesets to land changes. Always push a feature branch and open a pull request.
4. Open a pull request targeting `main` with a Conventional Commit title (`feat:`, `fix:`, `docs:`, `ci:`, `refactor:`, `test:`) and `Closes #<issue>` in the body. Leave merging (`gh pr merge`) to the human maintainer unless explicitly asked to merge a specific PR number.

## Verification Gate Before Pushing a Branch

- Run `CGO_ENABLED=0 go build ./...` and `CGO_ENABLED=0 go vet ./...`.
- Run `go test -race -shuffle=on -count=1 ./...`.
- Confirm `go mod tidy` leaves zero diff on `go.mod` and `go.sum`.
- When adding, removing, or moving entrypoints or packages, update `docs/architecture.ir.json`, re-render `docs/architecture`, and verify `./drawctl check docs/architecture.drawio.svg --repo . --strict` exits `0`.

## Hard Architecture Invariants

- Keep `CGO_ENABLED=0` pure Go (zero Graphviz, Electron, or CGO runtime dependencies) and clean-room OSI MIT licensing.
- Secret redlines: never open `.env*`, `*.tfvars`, `*.tfstate`, `*.pem`, or `*.key`; strip secret values from Kubernetes `Secret` and Terraform `sensitive = true` variables; reject `api_key` in repository `drawctl.yaml` with exit code `2`.
- Portable provenance: emit strictly repo-relative POSIX paths in `RepoFacts`, `DiagramIR`, `.drawio`, and `.drawio.svg`.

## Context Pointers

- [SPEC.md](SPEC.md) — when changing schemas, extractors, layout/geometry rules, or test seams
- [CONTRIBUTING.md](CONTRIBUTING.md) — for package boundaries, local `.githooks` setup, and PR checklist
- [docs/commands.md](docs/commands.md) — when changing CLI flags, config precedence, stream contract, or exit codes
- [docs/usage.md](docs/usage.md) — for end-to-end workflows and canonical `node.icon` stencil IDs
- [skills/drawctl/SKILL.md](skills/drawctl/SKILL.md) — when running the zero-API-key agent diagramming workflow
