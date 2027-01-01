# Contributing to `drawctl`

Thank you for contributing to **`drawctl`**! This guide covers local setup, architecture boundaries, testing, and pull request checks.

## Prerequisites

- **Go `>= 1.25`** (`CGO_ENABLED=0` — no C compiler, Graphviz, Python, or Electron needed)
- **Git**

## Quick Setup & Verification

```bash
git clone https://github.com/amanmagar/drawctl.git
cd drawctl

# Enable the local pre-push guard blocking direct pushes to main
git config core.hooksPath .githooks

# Build static binary
CGO_ENABLED=0 go build -o drawctl ./cmd/drawctl

# Vet and run tests with race detector
go vet ./...
go test -race -shuffle=on -count=1 ./...

# Verify drawctl's own architecture diagram
./drawctl check docs/architecture.drawio.svg --repo . --strict
```

## Repository Architecture

| Path | Responsibility |
| :--- | :--- |
| `cmd/drawctl` | Minimal CLI entrypoint delegating to `internal/cli.Main` |
| `internal/cli` | Flag parsing, subcommands (`extract`, `render`, `generate`, `sync`, `check`, `version`), exit codes |
| `pkg/config` | 5-layer YAML/env/flag config loading and strict validation |
| `pkg/facts` | `RepoFacts` (`drawctl/facts/v1`) schema types |
| `pkg/extract` | Safe repo walker, local/remote GitHub/GitLab/Terraform/OpenTofu Registry resolver, Go/TS/Proto/Docker/K8s/Terraform HCL2 extractors |
| `pkg/ir` | `DiagramIR` (`drawctl/ir/v1`) schema, decoding, and provenance/structure validator |
| `pkg/icons` | Canonical AWS4, Azure2, GCP, Kubernetes, Terraform, Helm, Karpenter, and Cloudflare stencil registry + pure-Go SVG glyphs |
| `pkg/geometry` | Rectangles, obstacles, `LabelRect` collision bounds, and computational-geometry validator |
| `pkg/layout` | Deterministic solvers for `context`, `containers`, `sequence`, and `deployment` views plus gap-aware orthogonal router |
| `pkg/render` | Pure-Go `.drawio` XML, self-rendered `.drawio.svg`, and compressed/uncompressed `<mxfile>` reader |
| `pkg/syncer` | Layout-preserving diagram reconciliation and stale/conflict handling |
| `pkg/check` | Offline zero-LLM provenance and drift checker with git-churn summary |
| `pkg/synth` | Multi-provider LLM synthesis (`net/http`), large-repo prompt compaction, and 2-turn closed-loop repair |
| `skills/drawctl` | Bundled agent skill (`SKILL.md`) for zero-API-key workflows |

## Hard Project Redlines

- **Pure Go & MIT only:** Keep `CGO_ENABLED=0` and standard MIT licensing. Do not add Graphviz, Electron, CGO, or non-OSI-licensed dependencies/code.
- **Secret safety:** Scanners must never open `.env*`, `*.tfvars`, `*.tfstate`, `*.pem`, or `*.key`, and must strip literal secret values from Kubernetes `Secret` and Terraform `sensitive = true` variables.
- **Portable provenance:** Emit only repo-relative POSIX paths in `RepoFacts`, `DiagramIR`, `.drawio`, and `.drawio.svg` — never local or temporary directory paths.
- **Offline tests:** All unit and integration tests must pass offline (`httptest` / local bare git repos).

## Development Workflow

All changes after `v0.1.0` follow an issue-first pull request process (also enforced for AI agents via [`AGENTS.md`](AGENTS.md) and locally via `.githooks/pre-push`):

1. Open or claim an issue describing the change.
2. Branch from `main` using `<type>/<issue>-<slug>` (e.g., `feat/7-azapi-icons` or `fix/11-ci-lint`).
3. Use Conventional Commits (`feat:`, `fix:`, `docs:`, `ci:`, `refactor:`, `test:`) so release changelogs stay accurate.
4. Open a pull request referencing `Closes #<issue>`, wait for CI checks to pass, and squash-merge into `main`.

## Pull Request Checklist

- [ ] `go mod tidy` produces no diff on `go.mod` / `go.sum`.
- [ ] `CGO_ENABLED=0 go build ./...` and `go vet ./...` succeed.
- [ ] `go test -race -shuffle=on -count=1 ./...` passes.
- [ ] If you added or moved top-level entrypoints or core packages, update `docs/architecture.ir.json`, re-render `docs/architecture.{drawio,drawio.svg}`, and verify `./drawctl check docs/architecture.drawio.svg --repo . --strict` exits `0`.
