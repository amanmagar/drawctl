# `drawctl` Commands & Configuration Reference

Complete CLI reference for `drawctl` (`github.com/amanmagar/drawctl`). Every command works with zero CGO, zero Graphviz (`dot`), and zero Electron (`draw.io` desktop).

## Global Synopsis

```text
drawctl [--config <path>] [--version | -v] <command> [args...]
```

| Global Flag | Description |
| :--- | :--- |
| `--config <path>`, `-config <path>` | Override automatic `drawctl.yaml` / `.drawctl.yaml` discovery with an explicit YAML file. Fails with exit code `2` if missing, empty, or invalid. |
| `--version`, `-version`, `-v` | Print single-line version and build metadata to `stdout` and exit `0`. |
| `--help`, `-h`, `help [command]` | Print root or per-command usage text to `stdout` and exit `0`. |

Flags may appear either before or after positional arguments. Pass `--` to end flag parsing.

### Stream Contract

- **`stdout`:** Machine-consumable output only — written artifact paths (`render`, `generate`, `sync`), JSON payloads (`extract` without `-o`, `version --json`), or summary report lines (`check`).
- **`stderr`:** Diagnostics, errors, `conflict:` messages (`sync`), `broken-provenance` / `uncovered-component` findings (`check`), and LLM repair progress (`generate`).

### Exit Codes

| Code | Meaning |
| :--- | :--- |
| `0` | Success (`check` found no broken provenance and no strict drift failures). |
| `1` | Runtime failure, `check` broken provenance or `--strict` drift detected, or `generate` exhausted LLM repair turns. |
| `2` | Invalid CLI usage or flags, unknown `drawctl.yaml` key, forbidden `api_key` in repo config, unsupported remote URL, unreadable file, or malformed IR/XML. |

---

## Commands

### `drawctl extract`

Extract deterministic structural facts (`drawctl/facts/v1` JSON) from a local repository, public GitHub/GitLab repository URL, or Terraform/OpenTofu Registry module URL.

```text
drawctl extract [path|url] [--ref <ref>] [--detail compact|full] [--exclude <glob,...>] [-o facts.json]
```

#### Arguments

- `[path|url]` — Local directory path (defaults to `.`) or remote URL:
  - **GitHub:** `https://github.com/<owner>/<repo>` (also accepts `/tree/<ref>` URLs)
  - **GitLab:** `https://gitlab.com/<group>/<repo>` (supports nested subgroups)
  - **Terraform Registry:** `https://registry.terraform.io/modules/<namespace>/<name>/<provider>[/<version|latest>]`
  - **OpenTofu Registry:** `https://registry.opentofu.org/modules/<namespace>/<name>/<provider>[/<version|latest>]`

Remote targets are shallow-fetched into an ephemeral temp workspace cleaned up automatically on exit (including errors). Every emitted path is strictly repo-relative POSIX format.

#### Flags

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--ref <ref>` | repo default | Branch, tag, or commit SHA for remote repositories. |
| `--detail <mode>` | `compact` (`extract.terraform_detail`) | `compact` promotes IAM/security-group/route bindings into edges/zones; `full` keeps detailed resource metadata. |
| `--exclude <glob,...>` | `extract.exclude` | Comma-separated glob patterns excluded from extraction (e.g., `mocks/**,testdata/**,vendor/**`). |
| `-o <file>` | `stdout` | Write `RepoFacts` JSON to `<file>` (creating parent directories as needed). Pass `-` for `stdout`. |

#### Supported Scanners

- **Go** (`go/ast`): modules, packages, `main` entrypoints, exported interfaces, goroutines/workers, HTTP/TCP/QUIC/gRPC listeners and dialers, internal dependency edges, test/mock demotion.
- **TypeScript:** `package.json` / `tsconfig.json` workspace topology, entrypoints, imports/exports, server/worker cues.
- **Protobuf:** `.proto` services, RPC methods, messages.
- **Containers & Kubernetes:** `Dockerfile` multi-stage graphs/`EXPOSE`/`ENTRYPOINT`, `docker-compose` services/networks/volumes/secrets, Kubernetes YAML (`Deployment`, `StatefulSet`, `DaemonSet`, `Service`, `Ingress`, `ConfigMap`, `Secret`/`ExternalSecret`).
- **Terraform / OpenTofu (`.tf`)** via pure-Go `hcl/v2`: provider-agnostic HCL2 graph (`required_providers`, `module`, `resource`, `data`, `variable`, `output`, `depends_on`) plus provider profiles for AWS, Azure, GCP, Kubernetes/Helm, and Cloudflare.

#### Secret Redlines

`extract` never opens `.env`, `.env.*`, `*.tfvars`, `*.tfvars.json`, `*.tfstate`, `*.tfstate.*`, `*.pem`, or `*.key`. Kubernetes `kind: Secret` strips `data`/`stringData` values (retaining only names, types, key names, and pod consumer edges), and Terraform `sensitive = true` variables omit literal `default` values.

---

### `drawctl render`

Validate a `drawctl/ir/v1` JSON document, solve deterministic per-view layouts, run computational-geometry validation, and emit both `<prefix>.drawio` and `<prefix>.drawio.svg`.

```text
drawctl render <ir.json> [-o prefix] [--types context,containers,sequence,deployment] [--detail compact|full]
```

#### Flags

| Flag | Default | Description |
| :--- | :--- | :--- |
| `-o <prefix>` | `architecture` (or `output` in `drawctl.yaml`) | Output file prefix. Trailing `.drawio` or `.drawio.svg` is stripped automatically. |
| `--types <list>` | all views in `<ir.json>` | Comma-separated subset of view types to render. Fails with exit code `2` if a requested type is absent from `<ir.json>`. |
| `--detail <mode>` | `compact` (`extract.terraform_detail`) | `compact` or `full` validation/layout detail level. |

#### Validation Gates

Before writing output, `render` enforces:

1. **IR validation:** schema `drawctl/ir/v1`, unique semantic node IDs (never `0` or `1`), non-empty `provenance` on internal nodes, no dangling edge endpoints, valid `plane`/`kind`/`type` values.
2. **Geometry validation:** `10px` grid snapping, zero sibling node overlaps, zero `LabelRect` overlaps on icon nodes, child containment inside parent frames, and zero orthogonal edge crossings through unrelated node interiors.

---

### `drawctl generate`

Run the full headless pipeline: `extract` → LLM synthesis with up to **2 closed-loop repair turns** → `sync` (if target diagram already exists) → emit `.drawio` and `.drawio.svg`.

```text
drawctl generate [path|url] [--ref <ref>] [-o prefix] [--types context,containers,sequence,deployment] [--detail compact|full] [--provider gemini|anthropic|openai|openai-compatible|ollama] [--model <model>] [--base-url <url>] [--prune]
```

#### Flags

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--ref <ref>` | repo default | Branch, tag, or commit SHA for remote repositories. |
| `-o <prefix>` | `docs/architecture` (`output`) | Output file prefix. If `<prefix>.drawio` or `<prefix>.drawio.svg` already exists, reconciles via `sync`. |
| `--types <list>` | `types` from config (or `containers`) | Comma-separated view types: `context`, `containers`, `sequence`, `deployment`. |
| `--detail <mode>` | `compact` | Extraction and layout detail level (`compact` or `full`). |
| `--provider <name>` | `gemini` (`llm.provider`) | `gemini`, `anthropic`, `openai`, `openai-compatible`, or `ollama`. |
| `--model <model>` | provider default (`llm.model`) | Override model name. |
| `--base-url <url>` | provider default (`llm.base_url`) | Custom OpenAI-compatible API endpoint (e.g., `http://localhost:11434/v1`, Groq, OpenRouter, vLLM). |
| `--prune` | `false` (`sync.prune`) | Delete removed elements when reconciling an existing diagram instead of marking them stale. |

#### Large-Repo Prompt Compaction

When serialized `RepoFacts` exceeds `80 KB`, `generate` automatically compacts package and resource lists before prompting the LLM so large monorepos remain within bounded token budgets while retaining entrypoints, boundaries, and key wiring.

---

### `drawctl sync`

Reconcile an updated `drawctl/ir/v1` specification into an existing `.drawio` or `.drawio.svg` file without losing manual edits.

```text
drawctl sync <existing.drawio|.drawio.svg> <ir.json> [-o out] [--prune]
```

#### Flags

| Flag | Default | Description |
| :--- | :--- | :--- |
| `-o <prefix>` | prefix of `<existing>` | Output file prefix for the reconciled `.drawio` and `.drawio.svg`. |
| `--prune` | `false` (`sync.prune`) | Delete removed elements instead of retaining them visually faded as stale. |

#### Reconciliation Behavior

- **Transparent decoding:** reads both uncompressed and deflate-compressed `<diagram>` payloads from `.drawio` and embedded `<svg content="...">` in `.drawio.svg`.
- **Matched elements** (by `id` / `data-model-id`): preserves manual `x`/`y`/`width`/`height`, manual edge waypoints, and custom styles; refreshes `data-provenance` and `data-commit`. If a manually edited label differs from a changed source label, preserves the manual label and emits a `conflict:` diagnostic to `stderr`.
- **Added elements:** placed in a non-overlapping staging band relative to their target container/tier.
- **Removed elements:** marked stale/faded for human review unless `--prune` is passed.

---

### `drawctl check`

Verify embedded `data-provenance` paths and detect uncovered repository drift completely **offline** with **zero LLM calls**.

```text
drawctl check <diagram.drawio|.drawio.svg> [--repo .] [--strict]
```

#### Flags

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--repo <dir>` | `.` | Path to the target repository root used to validate provenance paths and extract current entrypoints/services/workloads. |
| `--strict` | `false` (note: `true` in starter `drawctl.yaml`) | Fail with exit code `1` on uncovered entrypoint/service/workload warnings in addition to broken provenance errors. |

#### Reported Output & Exit Matrix

- **`stdout`:** `check PASS|PASS (with warnings)|FAIL: diagram=... repo=... checked_provenances=N broken_provenance=N uncovered_components=N strict=...` plus optional `git-churn:` summary comparing `data-commit` against current `HEAD`.
- **`stderr`:** Individual `ERROR broken-provenance ...` and `WARN|ERROR uncovered-component ...` records.
- **Exit `0`:** Zero broken provenances (and zero uncovered components if `--strict`).
- **Exit `1`:** Any broken provenance, or any uncovered component with `--strict`.
- **Exit `2`:** Missing/unreadable/malformed diagram XML or invalid `--repo` directory.

---

### `drawctl version`

Print version, commit SHA, build date, Go version, and target platform. Falls back to `runtime/debug.ReadBuildInfo()` when installed via `go install`, and honors `-ldflags` injection for release binaries.

```text
drawctl version [--json]
```

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--json` | `false` | Emit structured JSON (`version`, `commit`, `date`, `go_version`, `os`, `arch`). |

---

## Configuration Reference (`drawctl.yaml`)

### Precedence (Highest to Lowest)

1. CLI flags (`--...`)
2. Environment variables (`DRAWCTL_*`)
3. Repository config (`--config <path>`, `./drawctl.yaml`, or `./.drawctl.yaml`)
4. User config (`~/.config/drawctl/config.yaml`)
5. Built-in defaults

### Full `drawctl.yaml` Schema

```yaml
# Default output file prefix (writes <output>.drawio and <output>.drawio.svg)
output: docs/architecture

# Diagram view tabs generated by `drawctl generate`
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
  provider: gemini # gemini | anthropic | openai | openai-compatible | ollama
  model: gemini-2.5-pro
  # base_url: http://localhost:11434/v1

sync:
  prune: false

check:
  strict: true
```

Unknown keys fail fast with exit code `2`. Repository `drawctl.yaml` files **must never** contain an `api_key` field — `drawctl` rejects `api_key` with exit code `2` so credentials cannot be accidentally committed.

### Environment Variables

| Variable | Effect |
| :--- | :--- |
| `GEMINI_API_KEY` | API key for `--provider gemini`. |
| `ANTHROPIC_API_KEY` | API key for `--provider anthropic`. |
| `OPENAI_API_KEY` | API key for `--provider openai` (optional for custom `DRAWCTL_BASE_URL` / Ollama). |
| `DRAWCTL_OUTPUT` | Default output prefix. |
| `DRAWCTL_TYPES` | Comma-separated view types (`context,containers,sequence,deployment`). |
| `DRAWCTL_EXCLUDE` | Comma-separated exclude globs. |
| `DRAWCTL_TERRAFORM_DETAIL` | `compact` or `full`. |
| `DRAWCTL_PROVIDER` | `gemini`, `anthropic`, `openai`, `openai-compatible`, or `ollama`. |
| `DRAWCTL_MODEL` | LLM model override. |
| `DRAWCTL_BASE_URL` | Custom OpenAI-compatible API base URL. |
| `DRAWCTL_PRUNE` | `true` or `false` (`sync` default). |
| `DRAWCTL_STRICT` | `true` or `false` (`check` default). |
