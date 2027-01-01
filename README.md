# drawctl

[![CI](https://github.com/amanmagar/drawctl/actions/workflows/ci.yml/badge.svg)](https://github.com/amanmagar/drawctl/actions/workflows/ci.yml) [![Go Reference](https://pkg.go.dev/badge/github.com/amanmagar/drawctl.svg)](https://pkg.go.dev/github.com/amanmagar/drawctl) [![Go Version](https://img.shields.io/github/go-mod/go-version/amanmagar/drawctl)](https://go.dev/) [![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**`drawctl`** is a pure-Go (`CGO_ENABLED=0`), MIT-licensed CLI and Go library for generating, rendering, syncing, and drift-checking editable **Draw.io** (`.drawio` and self-rendered `.drawio.svg`) architecture diagrams from real codebases and infrastructure manifests.

Zero Graphviz (`dot`), zero Electron (`draw.io` desktop), zero headless Chromium, and zero CGO dependencies.

## Features

- **4 Dedicated Systems/DevOps Diagram Views:** `context` (3-band trust boundary), `containers` (Control Plane vs. Data Plane swimlanes), `sequence` (lifelines, activations, lifecycle phases), and `deployment` (nested VPC/subnet/cluster/pod/container topology)—single view or multi-tab workbook.
- **Cloud & IaC Service Icons (`node.icon`):** Native official Draw.io stencils & pure-Go vector badges for **AWS (`aws4`)**, **Azure (`azure2`)**, **Google Cloud**, **Kubernetes**, **Terraform**, **Helm**, **Karpenter**, and **Cloudflare**, plus corner-badged VPC/Subnet/Resource Group/Cluster frames.
- **Dual Editable Outputs:** Every render/sync emits both `<prefix>.drawio` (uncompressed multi-tab `<mxfile>` XML) and `<prefix>.drawio.svg` (self-rendered pure-Go SVG that displays natively in GitHub Markdown while embedding the editable `<mxfile>` XML).
- **Deterministic Multi-Language Fact Extraction (`extract`):** Scans **Go** (`go/ast`), **TypeScript**, **Protobuf/gRPC**, **Dockerfile**, **Docker Compose**, **Kubernetes YAML**, and **Terraform / OpenTofu (`.tf`)** via pure-Go `hcl/v2`, with automatic test/mock noise demotion.
- **Remote Git & Registry Resolution:** Extract directly from local paths or public **GitHub**, **GitLab**, **Terraform Registry** (`registry.terraform.io/modules/...`), and **OpenTofu Registry** (`registry.opentofu.org/modules/...`) URLs (`--ref <branch|tag|sha>`).
- **Strict Computational Geometry:** Grid-snapped (`10px`) coordinates, distributed perimeter ports (`exitX`/`exitY`/`entryX`/`entryY`), orthogonal corridor routing, and a geometry validator rejecting sibling overlaps, container escapes, and edge-through-box crossings.
- **Layout-Preserving Sync (`sync`):** Preserves manual coordinates, waypoints, and custom styles across code updates, places new nodes in a non-overlapping staging band, flags manual label conflicts on `stderr`, and marks removed nodes stale unless `--prune` is set.
- **Zero-LLM CI Drift Gate (`check`):** Validates embedded `data-provenance` paths and detects uncovered entrypoints, services, and workloads offline in milliseconds (`0` clean, `1` drift, `2` invalid usage/malformed).
- **Two Ways to Synthesize:**
  1. **Zero-API-Key Agent Plugin (`plugin.json` + `skills/drawctl/SKILL.md`):** AI coding agents (Antigravity, Claude Code, Cursor, Codex) drive `extract` -> semantic `drawctl/ir/v1` JSON -> `render` / `sync` -> `check` using their own LLM.
  2. **Headless CI / BYOK (`drawctl generate`):** Built-in `net/http` adapters for Gemini, Anthropic, OpenAI, and OpenAI-compatible / Ollama endpoints with up to 2 closed-loop repair turns.

## Examples

Explore real-world, multi-tab editable diagrams generated from major open-source Go and IaC repositories in [`examples/`](examples/README.md). Open any `.drawio` or `.drawio.svg` file in Draw.io Desktop, [app.diagrams.net](https://app.diagrams.net), or VS Code (`hediet.vscode-drawio`) to inspect and edit all included views (`context`, `containers`, `sequence`, and `deployment` where applicable; 3 tabs for `terraform-provider-azurerm`, 4 tabs for the others).

| Example | Domain / Stack | Source | Editable Files |
| :--- | :--- | :--- | :--- |
| **[aws-eks](examples/README.md#aws-eks-terraform-module)** | AWS · Terraform · EKS | [`terraform-aws-modules/terraform-aws-eks`](https://github.com/terraform-aws-modules/terraform-aws-eks) | [`.drawio`](examples/aws-eks/aws-eks.drawio) · [`.drawio.svg`](examples/aws-eks/aws-eks.drawio.svg) · [`.ir.json`](examples/aws-eks/aws-eks.ir.json) |
| **[gcp-gke](examples/README.md#gcp-gke-terraform-module)** | GCP · Terraform · GKE · K8s | [`terraform-google-modules/terraform-google-kubernetes-engine`](https://github.com/terraform-google-modules/terraform-google-kubernetes-engine) | [`.drawio`](examples/gcp-gke/gcp-gke.drawio) · [`.drawio.svg`](examples/gcp-gke/gcp-gke.drawio.svg) · [`.ir.json`](examples/gcp-gke/gcp-gke.ir.json) |
| **[azure-avm-vnet](examples/README.md#azure-avm-virtual-network-terraform-registry)** | Azure · Terraform Registry · AzAPI | [`Azure/avm-res-network-virtualnetwork`](https://registry.terraform.io/modules/Azure/avm-res-network-virtualnetwork/azurerm/latest) | [`.drawio`](examples/azure-avm-vnet/azure-avm-vnet.drawio) · [`.drawio.svg`](examples/azure-avm-vnet/azure-avm-vnet.drawio.svg) · [`.ir.json`](examples/azure-avm-vnet/azure-avm-vnet.ir.json) |
| **[hugo](examples/README.md#hugo-static-site-engine)** | Go CLI · Build Pipeline | [`gohugoio/hugo`](https://github.com/gohugoio/hugo) | [`.drawio`](examples/hugo/hugo.drawio) · [`.drawio.svg`](examples/hugo/hugo.drawio.svg) · [`.ir.json`](examples/hugo/hugo.ir.json) |
| **[terraform-provider-azurerm](examples/README.md#terraform-provider-azurerm)** | Go gRPC Provider (15K+ files) | [`hashicorp/terraform-provider-azurerm`](https://github.com/hashicorp/terraform-provider-azurerm) | [`.drawio`](examples/terraform-provider-azurerm/terraform-provider-azurerm.drawio) · [`.drawio.svg`](examples/terraform-provider-azurerm/terraform-provider-azurerm.drawio.svg) · [`.ir.json`](examples/terraform-provider-azurerm/terraform-provider-azurerm.ir.json) |

<details open>
<summary><strong>Preview: AWS EKS Terraform Module (Deployment View with AWS4 Icons)</strong></summary>

![terraform-aws-eks Deployment View](examples/aws-eks/preview.png)

</details>

<details>
<summary><strong>Preview: GCP GKE Terraform Module (Deployment View)</strong></summary>

![terraform-google-kubernetes-engine Deployment View](examples/gcp-gke/preview.png)

</details>

<details>
<summary><strong>Preview: Azure AVM Virtual Network (Terraform Registry Deployment View)</strong></summary>

![Azure AVM Virtual Network Deployment View](examples/azure-avm-vnet/preview.png)

</details>

<details>
<summary><strong>Preview: Hugo Static Site Engine (Control Plane vs. Data Plane Containers View)</strong></summary>

![Hugo Containers View](examples/hugo/preview.png)

</details>

## Documentation

- **[Usage Guide](docs/usage.md)** — installation, Agent Plugin & headless CI workflows, `drawctl/ir/v1` authoring, and full AWS/Azure/GCP/K8s/Terraform `node.icon` catalog
- **[Commands & Config Reference](docs/commands.md)** — every command, flag, `drawctl.yaml` option, `DRAWCTL_*` env var, stream contract, and exit code
- **[Showcase Examples](examples/README.md)** — real-world diagrams for AWS EKS, GCP GKE, Azure AVM VNet, Hugo, and `terraform-provider-azurerm`
- **[Self-Architecture Diagram](docs/architecture.drawio.svg)** — `drawctl` diagramming itself ([`docs/architecture.drawio`](docs/architecture.drawio), [`docs/architecture.ir.json`](docs/architecture.ir.json)), verified in CI via `drawctl check --strict`
- **[Specification](SPEC.md)** · **[Contributing](CONTRIBUTING.md)** · **[Agent Rules](AGENTS.md)** · **[Changelog](CHANGELOG.md)** · **[Security](SECURITY.md)** · **[llms.txt](llms.txt)**

## Installation & Build

Requires Go `>= 1.25` when building from source. No CGO or external binaries are required.

```bash
# Install via Go
CGO_ENABLED=0 go install github.com/amanmagar/drawctl/cmd/drawctl@latest

# Or download a prebuilt static binary from GitHub Releases
# https://github.com/amanmagar/drawctl/releases

# Or build from source
git clone https://github.com/amanmagar/drawctl.git
cd drawctl
CGO_ENABLED=0 go build -o drawctl ./cmd/drawctl
```

## Quickstart

### 1. Zero-API-Key Agent / Manual IR Workflow

```bash
# Extract compact deterministic facts from a local repo, GitHub/GitLab URL, or Terraform/OpenTofu Registry module
drawctl extract . -o /tmp/facts.json
drawctl extract https://github.com/coredns/coredns --ref master -o /tmp/coredns-facts.json
drawctl extract https://registry.terraform.io/modules/Azure/avm-res-network-virtualnetwork/azurerm/latest -o /tmp/vnet-facts.json

# Author a semantic drawctl/ir/v1 JSON spec grounded in facts.json, then render .drawio + .drawio.svg
drawctl render /tmp/arch.ir.json -o docs/architecture

# Reconcile updated IR into an existing manually polished diagram
drawctl sync docs/architecture.drawio /tmp/arch.ir.json

# Verify provenance and check for drift offline (zero LLM calls)
drawctl check docs/architecture.drawio.svg --repo . --strict
```

### 2. Headless Generation (`drawctl generate`)

```bash
export GEMINI_API_KEY="..."
drawctl generate . -o docs/architecture --types context,containers,sequence,deployment
```

## CLI Commands & Exit Codes

All diagnostic messages and warnings are written to `stderr`; artifact paths and JSON output go to `stdout`.

| Command | Purpose | Key Flags |
| :--- | :--- | :--- |
| `drawctl extract [path\|url]` | Extract `RepoFacts` JSON (`drawctl/facts/v1`) from local dir, GitHub/GitLab URL, or Terraform/OpenTofu Registry module URL | `--ref <branch\|tag\|sha>`, `--detail compact\|full`, `--exclude <glob,...>`, `-o <facts.json>` |
| `drawctl render <ir.json>` | Validate `drawctl/ir/v1` IR, solve layouts, validate geometry, emit `.drawio` + `.drawio.svg` | `-o <prefix>`, `--types context,containers,sequence,deployment`, `--detail compact\|full` |
| `drawctl generate [path\|url]` | Extract facts, synthesize IR via LLM with 2-turn repair, sync if target exists, emit artifacts | `--ref <ref>`, `-o <prefix>`, `--types ...`, `--detail compact\|full`, `--provider ...`, `--model ...`, `--base-url <url>`, `--prune` |
| `drawctl sync <existing> <ir.json>` | Reconcile updated IR into existing `.drawio` or `.drawio.svg` preserving manual geometry/styles | `-o <prefix>`, `--prune` |
| `drawctl check <diagram>` | Offline provenance & drift verification (`0` clean, `1` drift, `2` malformed/usage) | `--repo <dir>`, `--strict` |
| `drawctl version` | Print version, commit SHA, build date, Go version, and platform | `--json` |

Global flags: `--config <path>` (overrides automatic `drawctl.yaml` / `.drawctl.yaml` discovery), `--version` / `-v`.

See the full [Commands & Configuration Reference](docs/commands.md) for every flag, stream contract, and config rule.

### Exit Codes

- `0` — Clean success (`check` passes with no broken provenance and no strict drift failures).
- `1` — Runtime failure, `check` broken provenance or `--strict` drift detected, or `generate` exhausted repair turns.
- `2` — Invalid CLI flags/usage, unknown config keys, forbidden `api_key` in `drawctl.yaml`, unsupported remote URL, unreadable file, or malformed IR/XML.

## Configuration (`drawctl.yaml`)

`drawctl` loads configuration in strict precedence order (highest to lowest):

1. CLI flags (`--...`)
2. Environment variables (`DRAWCTL_*`)
3. Repository config (`--config <path>`, or `./drawctl.yaml`, or `./.drawctl.yaml`)
4. User config (`~/.config/drawctl/config.yaml`)
5. Built-in defaults

Starter `drawctl.yaml`:

```yaml
output: docs/architecture
types:
  - context
  - containers
  - sequence
  - deployment
extract:
  exclude:
    - "mocks/**"
    - "testdata/**"
    - "vendor/**"
  terraform_detail: compact # compact | full
llm:
  provider: gemini
  model: gemini-2.5-pro
  # base_url: http://localhost:11434/v1
sync:
  prune: false
check:
  strict: true
```

Unknown keys in `drawctl.yaml` fail fast with exit code `2`. Repository config files **must never** contain an `api_key` field—`drawctl` rejects `api_key` with exit code `2` so secrets cannot be accidentally committed.

### Environment Variables (BYOK & Overrides)

| Variable | Effect |
| :--- | :--- |
| `GEMINI_API_KEY` | API key for `--provider gemini` |
| `ANTHROPIC_API_KEY` | API key for `--provider anthropic` |
| `OPENAI_API_KEY` | API key for `--provider openai` (optional when using custom `DRAWCTL_BASE_URL` / Ollama) |
| `DRAWCTL_OUTPUT` | Default output file prefix |
| `DRAWCTL_TYPES` | Comma-separated view types (`context,containers,sequence,deployment`) |
| `DRAWCTL_EXCLUDE` | Comma-separated glob patterns excluded during extraction |
| `DRAWCTL_TERRAFORM_DETAIL` | `compact` (promote IAM/SG/route bindings to edges/zones) or `full` (explicit binding nodes) |
| `DRAWCTL_PROVIDER` | `gemini`, `anthropic`, `openai`, `openai-compatible`, or `ollama` |
| `DRAWCTL_MODEL` | LLM model override |
| `DRAWCTL_BASE_URL` | Custom OpenAI-compatible base URL (e.g., `http://localhost:11434/v1`, OpenRouter, Groq, vLLM) |
| `DRAWCTL_PRUNE` | `true` or `false` (`sync` prune default) |
| `DRAWCTL_STRICT` | `true` or `false` (`check` strict mode default) |

## Agent Plugin Installation

This repository bundles an Agent Plugin manifest (`plugin.json`) and skill instructions (`skills/drawctl/SKILL.md`):

- **Antigravity:** Load or reference this repository's `plugin.json` and `skills/drawctl/SKILL.md`, and ensure `drawctl` is built on `PATH` (or invoke `go run ./cmd/drawctl`).
- **Claude Code / Cursor / Codex:** Copy or symlink `skills/drawctl/SKILL.md` into your project or global skills directory (for example `.claude/skills/drawctl/SKILL.md` or `~/.codex/skills/drawctl/SKILL.md`).

The skill uses the agent's own reasoning to translate `drawctl extract` output into validated `drawctl/ir/v1` JSON—requiring **zero** `GEMINI_API_KEY`, `ANTHROPIC_API_KEY`, or `OPENAI_API_KEY`.

## Metadata-Only Secret Safety & Portable Provenance

`drawctl` enforces strict secret and path hygiene across every scanner and renderer:

- **Blocked Secret Files:** Never opens or reads `.env`, `.env.*`, `*.tfvars`, `*.tfvars.json`, `*.tfstate`, `*.tfstate.*`, `*.pem`, or `*.key`.
- **Metadata-Only Extraction:** Kubernetes `kind: Secret` strips `data` and `stringData` values (retaining only `metadata.name`, `type`, key names, and pod consumer edges). Terraform `variable` blocks with `sensitive = true` record only variable name, sensitivity flag, and path—never literal `default` values.
- **Portable Provenance:** Every internal diagram node records repo-relative POSIX paths in `data-provenance` and the git SHA in `data-commit`, with zero local or temporary directory paths.

## License

MIT License — see [LICENSE](LICENSE).
