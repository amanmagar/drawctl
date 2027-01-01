# Changelog

All notable changes to `drawctl` will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- GitHub issue forms (`bug_report.yml`, `feature_request.yml`, `config.yml`), pull request template, `SECURITY.md`, and `CHANGELOG.md`.

## [0.1.0] - 2027-01-01

### Added
- Pure-Go (`CGO_ENABLED=0`), MIT-licensed CLI and reusable core library (`github.com/amanmagar/drawctl`) with zero Graphviz, Electron, or CGO dependencies.
- Core commands: `extract`, `render`, `generate`, `sync`, `check`, and `version` (`--version`, `-v`, `--json`).
- Deterministic multi-language fact extraction for Go (`go/ast`), TypeScript, Protobuf/gRPC, Dockerfile, Docker Compose, Kubernetes YAML, and Terraform/OpenTofu (`.tf`) via `hcl/v2`, with strict secret redlines and metadata-only secret-flow modeling.
- Remote source resolution for public GitHub, GitLab, Terraform Registry (`registry.terraform.io/modules/...`), and OpenTofu Registry (`registry.opentofu.org/modules/...`) URLs with `--ref`.
- Dedicated layout solvers for `context`, `containers`, `sequence`, and `deployment` views with gap-aware orthogonal edge routing and strict computational-geometry validation (`LabelRect` and overlap checks).
- Dual editable output artifacts: uncompressed multi-tab `<prefix>.drawio` and self-rendered pure-Go `<prefix>.drawio.svg` embedding `<mxfile>` XML.
- Official cloud and IaC stencil support (`node.icon`) across AWS (`aws4`), Azure (`azure2`), GCP, Kubernetes, Terraform/OpenTofu, Helm, Karpenter, and Cloudflare, plus corner-badged boundary frames.
- Headless multi-provider LLM synthesis (`generate`) with Gemini, Anthropic, OpenAI, and OpenAI-compatible/Ollama adapters, automatic large-repo prompt compaction (`> 80 KB`), and 2-turn closed-loop repair.
- Layout-preserving diagram reconciliation (`sync`) and zero-LLM offline provenance/drift verification (`check --strict`).
- Bundled Agent Plugin (`plugin.json` + `skills/drawctl/SKILL.md`), 5 real-world showcase examples (`examples/`), self-architecture diagram (`docs/architecture.*`), full docs (`docs/commands.md`, `docs/usage.md`, `CONTRIBUTING.md`, `llms.txt`), GitHub Actions CI, Dependabot, and GoReleaser configuration.
