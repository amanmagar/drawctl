# drawctl — Phase 1 Specification

## Problem Statement

Systems, cloud-native, infrastructure, and DevOps engineers—as well as open-source contributors onboarding onto complex daemons, proxies, Kubernetes operators, and infrastructure CLIs—still rely on **Draw.io** (`diagrams.net`) rather than Mermaid for production architecture diagrams. Mermaid auto-layout breaks down quickly when diagrams require nested trust boundaries, swimlanes, Control Plane vs. Data Plane separation, and readable orthogonal routing.

Existing code-to-diagram tools fall short for this audience in three ways:

1. **Web-oriented Mermaid generators miss the systems niche.** Tools like GitDiagram focus on CRUD web applications, produce uneditable Mermaid layouts, and require sending code through third-party web apps rather than living inside the repository alongside PR review.
2. **Static import dumpers produce unreadable hairballs.** Raw package-import parsers flatten dozens of packages—including `mocks`, test helpers, and utility packages—into identical boxes with hundreds of straight-line crossing arrows, hiding the actual architectural mental model (entrypoints, Control Plane vs. Data Plane, request lifecycles, and runtime topology).
3. **Existing Draw.io skill wrappers carry heavy runtime and licensing friction.** Script-heavy tools depend on non-OSI licenses (`MITNC-1.0`, which explicitly excludes Anthropic/Claude), Python environments, Graphviz (`dot`), and the ~400 MB Electron `draw.io` desktop app—making them fragile in sandboxes, headless CI, and serverless backends. Meanwhile, third-party diagram catalogs silently drift out of sync with upstream repositories.

## Solution

**`drawctl`** is a clean-room, **MIT-licensed**, **100% pure-Go (`CGO_ENABLED=0`)** static CLI binary paired with an attached Agent Plugin/Skill (`plugin.json` + `SKILL.md`), built around a single reusable Go core engine that powers three surfaces:

1. **Standalone CLI & CI (`drawctl generate`, `extract`, `render`, `sync`, `check`)** — works in any terminal or CI pipeline with zero Electron, Graphviz, or CGO dependencies. Supports both `--` flags and a single declarative repo config file (`drawctl.yaml` / `.drawctl.yaml`), plus built-in multi-provider LLM API keys (`GEMINI_API_KEY`, `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, or OpenAI-compatible endpoints / Ollama) for headless generation with closed-loop validation and repair.
2. **AI Coding Agent Skill (`skills/drawctl/SKILL.md`)** — lets coding agents (Antigravity, Claude Code, Cursor, Codex) drive `drawctl extract` → reasoning → `drawctl render` using the agent's own LLM with zero extra API keys configured.
3. **Future Phase 2 Public OSS Web Catalog & HTTP API** — imports the exact same Go core packages to generate, cache by git commit SHA, serve in an embedded Draw.io viewer, and offer 1-click `.drawio` / `.drawio.svg` downloads.

Under the hood, `drawctl` accepts either a **local directory path** or a **public GitHub / GitLab repository URL** (with optional `--ref`), resolves the exact git commit SHA, and extracts deterministic ground-truth facts from **Go**, **TypeScript**, **Protobuf/gRPC**, **Dockerfile**, **Docker Compose**, **Kubernetes**, and **Terraform / OpenTofu (`.tf`)** manifests; synthesizes a validated semantic **Architecture IR** spanning four selectable Systems/DevOps diagram types (`context`, `containers`, `sequence`, `deployment`); runs dedicated deterministic layout solvers with strict computational-geometry validation (zero overlaps, zero edge-through-box crossings); emits **both `.drawio` and self-rendered `.drawio.svg`** (rendering natively on GitHub Markdown while remaining fully editable in Draw.io); preserves manual architect edits on `sync`; and detects repository drift in milliseconds with zero LLM calls via `check`.

## User Stories

### Systems & Cloud Architect
1. As a systems architect, I want to generate editable `.drawio` files instead of Mermaid text, so that I can refine, annotate, and reuse diagrams inside Draw.io Desktop, VS Code, and Confluence.
2. As a systems architect, I want self-rendered `.drawio.svg` output alongside `.drawio`, so that diagrams render natively inside GitHub `README.md` / `ARCHITECTURE.md` while keeping the full editable Draw.io XML embedded inside the SVG.
3. As a systems architect, I want to choose among four distinct diagram types (`context`, `containers`, `sequence`, `deployment`)—individually or combined as tabs in one `.drawio` workbook—so that each view answers a different architectural question cleanly.
4. As a systems architect, I want clear separation between External callers, Edge/Ingress, Control Plane, Data Plane, Observability, and State/Origins (using swimlanes, semantic colors, and an auto-generated Legend), so that I can read complex distributed systems at a glance.
5. As a systems architect, I want orthogonal edge routing with distributed perimeter ports and explicit protocol labels, so that arrows never stack, cut through unrelated boxes, or obscure text.
6. As a systems architect, I want `drawctl sync` to preserve my manual `x/y/width/height` coordinates and custom styles when regenerating from updated code, so that polishing a diagram is never wasted work.
7. As a systems architect, I want newly introduced components placed cleanly in a non-overlapping staging area during `sync` and removed components marked as reviewable stale elements (unless `--prune` is passed), so that I can review architectural changes intentionally.
8. As a cloud architect, I want **all** Terraform / OpenTofu (`.tf`) resources—including IAM roles/policy attachments, security group rules, route table associations, and listener/target attachments—extracted faithfully and rendered clearly as labeled security/routing edges, public/private subnet zones, or expandable nodes (`compact` vs. `full` detail mode), so that diagrams stay readable without ever losing critical infrastructure wiring.
9. As a cloud architect, I want secret stores and secret-consumption flows (AWS Secrets Manager, GCP Secret Manager, Azure Key Vault, Vault, Kubernetes `Secret`/`ExternalSecret`, Terraform `sensitive = true` variables, Docker Compose `secrets:`, and env-var key names) captured strictly from metadata, so that security boundaries are visible without ever risking leaked secret values.

### Open-Source Contributor
10. As an OSS contributor onboarding onto an unfamiliar Go or TypeScript systems repository, I want noisy packages like `mocks`, test suites, and generic helpers automatically demoted or excluded, so that I see the real architecture instead of 60+ flat boxes.
11. As an OSS contributor, I want to pass a public GitHub or GitLab repository URL directly to `drawctl extract` or `drawctl generate` without manually cloning it first (with automatic temp-directory cleanup and exact commit SHA stamping), so that I can map any public systems repo in one command.
12. As an OSS contributor, I want to pin remote extraction or generation to a specific branch, tag, or commit SHA via `--ref`, so that I can generate reproducible architecture snapshots for any release or PR.
13. As an OSS contributor, I want a `sequence` diagram view tracing startup, primary request flow, and live config reload lifecycles, so that I understand runtime execution order before reading thousands of lines of code.
14. As an OSS contributor, I want every internal node to carry repo-relative `data-provenance` paths (never machine-local absolute paths), so that diagrams are portable across contributors and lead me straight to the owning packages and files.
15. As an OSS contributor, I want diagrams pinned to the git commit SHA they were generated from (`data-commit`), so that I immediately know whether a diagram reflects the current codebase.

### DevOps & CI Engineer
16. As a DevOps engineer, I want to install `drawctl` as a single zero-dependency static binary (`CGO_ENABLED=0`) on macOS, Linux, and Windows, so that I never have to manage Python virtualenvs, Graphviz, or Electron/Xvfb in CI.
17. As a DevOps engineer, I want `drawctl check` to verify diagram provenance and detect repository drift without calling an LLM, so that PR gates run in milliseconds with zero token cost.
18. As a DevOps engineer, I want `drawctl check` to return deterministic exit codes (`0` clean, `1` drift/broken provenance, `2` invalid usage or malformed file), so that CI workflows can fail or comment reliably on PRs.
19. As a DevOps engineer, I want `drawctl check` to flag both broken/deleted references and newly added top-level entrypoints or deployable services uncovered by the diagram, so that architecture docs stay honest as the system grows.
20. As a DevOps engineer, I want to run `drawctl generate` headlessly in CI using `GEMINI_API_KEY`, `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`, or an OpenAI-compatible base URL (such as Ollama, Groq, OpenRouter, or vLLM), so that diagrams can be regenerated automatically without an AI IDE open.
21. As a DevOps engineer, I want to commit a single `drawctl.yaml` config file (output prefix, diagram types, exclude patterns, provider/model defaults, and strict check settings) while still being able to override any setting with `--` flags or env vars, so that teammates and CI can run `drawctl generate` and `drawctl check` consistently without long flag chains.
22. As a DevOps engineer, I want `drawctl` to extract container, service, and cloud infrastructure boundaries from `Dockerfile`, `docker-compose`, Kubernetes manifests, Protobuf/gRPC specs, and Terraform / OpenTofu (`.tf`) modules, resources, and IAM/security/routing bindings, so that deployment and RPC topology reflect real runtime infrastructure.
23. As a DevOps engineer, I want `drawctl generate` to validate LLM output against real extracted repo paths and geometry constraints and auto-repair invalid drafts, so that CI does not commit hallucinated nodes or broken layouts.

### AI Coding Agent User
24. As a user of Antigravity, Claude Code, Cursor, or Codex, I want to install the bundled `drawctl` Agent Plugin/Skill from the same monorepo, so that I can generate professional Draw.io diagrams using my agent's existing subscription with zero extra API keys.
25. As an AI coding agent, I want `drawctl extract` to output compact, high-signal `RepoFacts` JSON instead of forcing me to scan every file blindly, so that I stay grounded in accurate code facts and save context tokens.
26. As an AI coding agent, I want `drawctl render` to return structured, actionable error messages when an Architecture IR fails schema, provenance, or layout validation, so that I can fix the IR deterministically on the next turn.
27. As an AI coding agent, I want a clear `SKILL.md` workflow separating fact extraction, semantic IR authoring, layout rendering, and verification, so that I never waste tokens hand-computing raw Draw.io `mxCell` pixel coordinates.

### Core Engine & Phase 2 Web Catalog Integrator
28. As a maintainer of the future Phase 2 Web Catalog, I want the extractor, synthesizer, layout engine, validator, renderer, syncer, and checker exposed as clean Go library packages, so that an HTTP API server can invoke the entire pipeline in-process without shelling out.
29. As a maintainer of the future Phase 2 Web Catalog, I want generated artifacts deterministically keyed by `(repo, commitSHA, types)`, so that cached OSS diagrams can be served instantaneously and accurately labeled as stale when upstream `HEAD` advances.
30. As an open-source adopter or enterprise team, I want the entire repository licensed under standard OSI MIT (with zero `MITNC-1.0` restrictions), so that anyone can use, modify, self-host, or integrate `drawctl` with any AI tool or platform without legal blockers.

## Implementation Decisions

### 1. Pure-Go Single-Binary Architecture & Monorepo Packaging
- The repository is a single MIT-licensed Go monorepo (`CGO_ENABLED=0`) containing:
  - Reusable Go core library packages for extraction, IR validation, LLM synthesis, layout solving, geometry validation, rendering, syncing, and drift checking.
  - The CLI binary entrypoint (`drawctl`).
  - The bundled Agent Plugin/Skill (`plugin.json` + `SKILL.md`) invoking `drawctl` on `PATH` (or via `go run` during development).
- Strictly **zero CGO**, **zero Graphviz (`dot`)**, and **zero Electron (`draw.io` desktop)** dependencies across all commands.

### 2. Fact Extractor Module (`Extractor`)
- Includes a **Repository Source Resolver** that accepts a local directory path, a **public GitHub / GitLab repository URL**, or a **Terraform / OpenTofu Registry module URL** (`registry.terraform.io/modules/...`, `registry.opentofu.org/modules/...`) with optional `--ref <branch|tag|sha>`:
  - Remote repositories are shallow-fetched into an ephemeral temp workspace (cleaned up automatically on exit, including on errors).
  - Resolves and stamps the exact git `commit` SHA in `RepoFacts`.
  - Guarantees strictly **repo-relative POSIX paths** in `RepoFacts` with zero local or temp-directory path leakage.
- Produces a deterministic, compact `RepoFacts` JSON document.
- **v1 deep extractors:**
  - **Go (`go/ast`, `go/parser`, `go/token`)**: module path, packages, `main` CLI/daemon entrypoints, exported interfaces, goroutine/worker spawning patterns, HTTP/TCP/QUIC/gRPC listener and dialer boundaries, internal dependency edges, and automatic demotion/tagging of test-only/mock packages (`mocks`, `*_test.go`, `internal/test`, etc.).
  - **TypeScript (pure-Go lexical/structural scanner)**: `package.json` and `tsconfig.json` workspace topology, entrypoints, module imports/exports, and HTTP/WebSocket/gRPC/worker listener cues.
  - **Systems & Infrastructure manifests**: Protobuf (`.proto` services, RPC methods, messages), `Dockerfile` (multi-stage build graph, `EXPOSE` ports, `ENTRYPOINT`/`CMD`), `docker-compose` (services, networks, volumes, port mappings, dependencies), and Kubernetes YAML manifests (`Deployment`, `StatefulSet`, `DaemonSet`, `Service`, `Ingress`, `ConfigMap`/`Secret` references).
  - **Terraform / OpenTofu (`.tf`) via pure-Go `hcl/v2` (`CGO_ENABLED=0`, MPL-2.0)**:
    - *Layer 1 — Provider-Agnostic HCL2 Graph*: parses `required_providers`, `module` blocks, `resource`/`data` blocks, `variable`/`output` boundaries, HCL expression references, and explicit `depends_on` for *every* provider automatically, with repo-relative `file:line` provenance (no `terraform` binary required).
    - *Layer 2 — Extensible Provider Profiles*: ships built-in declarative classification profiles mapping resource types to `{plane, role, network_zone, binding_kind}` for **AWS (`aws_*`)**, **GCP (`google_*`)**, **Azure (`azurerm_*`)**, **Kubernetes/Helm (`kubernetes_*`, `helm_*`)**, and **Cloudflare (`cloudflare_*`)**, with automatic generic-heuristic fallback for any other provider and a simple profile registry so new providers can be added without modifying the HCL parser.
    - *Zero-Loss Wiring & Edge Promotion*: **never discards** Terraform glue/binding resources (IAM roles and policy attachments, security group rules, route table associations, listener/target-group attachments). All bindings are extracted faithfully; in default `compact` architectural views, binding/rule resources are promoted into **labeled security/routing edges** (e.g., ports, protocols, IAM trust grants) and **public/private subnet zone annotations** so diagrams stay clear *without* hiding critical wiring. Switching to `full` detail mode (`extract.terraform_detail: full` or `--detail full`) renders binding resources as explicit nodes for fine-grained infrastructure audits.
    - *Secret safety*: declarative `.tf` only (see **Metadata-Only Secret Flow Modeling** below).
  - **Metadata-Only Secret Flow Modeling (names and wiring only, never values)**:
    - *Terraform / OpenTofu (`.tf`)*: captures secret-store and KMS resources (`aws_secretsmanager_secret`, `aws_ssm_parameter`, `aws_kms_key`, `google_secret_manager_secret`, `azurerm_key_vault*`, `vault_*`) and `variable` declarations marked `sensitive = true` (recording only the variable name and sensitivity flag, never literal `default` values).
    - *Kubernetes manifests*: captures `ExternalSecret`, `SecretStore`, `kind: Secret` (`metadata.name`, `type`, and key names only—strictly stripping `data`/`stringData` values), plus pod references (`secretKeyRef`, `envFrom.secretRef`, `volumes[].secret`) to draw exact `Secret Store → Pod` trust edges.
    - *Docker Compose & Go/TS code*: captures top-level `secrets:` blocks (secret names and consuming services) and environment-variable key names referenced via `os.Getenv` / `process.env`.
    - *Hard zero-value guardrail*: **never** opens `.env*`, `*.tfvars`, `*.tfstate`, or private key files (`*.pem`, `*.key`), and strips literal values from `kind: Secret` and `sensitive = true` defaults so no secret value can ever enter `RepoFacts`, `DiagramIR`, `.drawio`, or `.drawio.svg`.
- Non-v1 languages fall back cleanly to directory/manifest discovery without failing extraction.

### 3. Canonical Architecture IR Contract (`DiagramIR`)
Every diagram rendered by `drawctl` passes through a single validated JSON intermediate representation separating semantics from geometry:

```json
{
  "schema": "drawctl/ir/v1",
  "metadata": {
    "title": "edge-gateway",
    "repo": "github.com/acme/edge-gateway",
    "commit": "a1b2c3d4",
    "generated_at": "2026-12-28T13:00:00Z"
  },
  "views": [
    {
      "type": "containers",
      "title": "Runtime Architecture",
      "nodes": [
        {
          "id": "grpc_ingress",
          "label": "gRPC Ingress Server",
          "sublabel": "TLS termination & RPC routing",
          "role": "service",
          "plane": "edge",
          "parent": "gateway_boundary",
          "provenance": ["cmd/gateway", "internal/ingress", "proto/gateway.proto"]
        },
        {
          "id": "dispatch_worker",
          "label": "Dispatch Worker Pool",
          "sublabel": "Async job execution & retries",
          "role": "service",
          "plane": "data",
          "parent": "gateway_boundary",
          "provenance": ["internal/worker", "deploy/k8s/worker.yaml"]
        }
      ],
      "edges": [
        {
          "id": "ingress_to_worker",
          "source": "grpc_ingress",
          "target": "dispatch_worker",
          "label": "Enqueue job (gRPC)",
          "protocol": "grpc",
          "kind": "async"
        }
      ],
      "steps": []
    }
  ]
}
```

- **Allowed `type` values**: `context`, `containers`, `sequence`, `deployment`.
- **Allowed `plane` values**: `external`, `edge`, `control`, `data`, `state`, `observability`.
- **Allowed edge `kind` values**: `data`, `control`, `async`, `config`, `observe`, `sync`, `return`.
- **Optional Cloud & IaC Icons (`node.icon`)**: supports canonical IDs and raw Terraform resource aliases across **AWS (`aws4`)**, **Azure (`azure2`)**, **GCP**, **Kubernetes**, **Terraform/OpenTofu**, **Helm**, **Karpenter**, and **Cloudflare** (`60×60` pure icons with bottom labels and corner-badged boundary group frames).
- **Hard validation rules** (enforced before layout):
  - Every non-`external` node **must** carry at least one `provenance` entry that resolves to a real path present in `RepoFacts` (anti-hallucination gate).
  - Node IDs must be stable semantic identifiers (lowercase slug/snake_case), unique per view, and never use reserved Draw.io IDs `0` or `1`.
  - No dangling edge `source` or `target` IDs.
  - Per-view readability caps (default target: 6–16 primary nodes for `context`/`containers`/`deployment`, bounded lifelines/steps for `sequence`) with clear errors if exceeded.
  - `sequence` views use ordered `steps` referencing declared participant `nodes` to drive deterministic lifeline/time-step placement.

### 4. Synthesizer & Closed-Loop Repair Module (`Synthesizer`)
- Powers `drawctl generate` and the future Phase 2 Web Catalog API via a narrow `Completer` interface implemented using pure-Go `net/http` adapters:
  - **Gemini** (`GEMINI_API_KEY`)
  - **Anthropic** (`ANTHROPIC_API_KEY`)
  - **OpenAI / OpenAI-compatible** (`OPENAI_API_KEY`, optional `DRAWCTL_BASE_URL` and `DRAWCTL_MODEL` covering OpenRouter, Groq, vLLM, and local Ollama)
- Execution loop:
  1. Run `Extractor` to produce compact `RepoFacts` (pruning test/mock noise while retaining summary counts). When serialized facts exceed `80 KB`, apply automatic prompt compaction so large monorepos stay within bounded LLM token budgets.
  2. Prompt the configured provider with the requested diagram types, `RepoFacts`, and strict `drawctl/ir/v1` JSON contract.
  3. Validate the returned IR against schema rules, real `RepoFacts` provenance paths, and layout geometry constraints.
  4. On any validation failure, feed the exact structured error list back to the provider for up to **2 repair turns**.
  5. Fail with a clear non-zero exit status if the IR remains invalid after repair attempts rather than emitting a broken or hallucinated diagram.

### 5. Dedicated Per-View Layout Solvers & Strict Geometry Validator
- Rather than falling back to a flat generic grid, each of the four selectable diagram types has its own deterministic layout solver snapping all coordinates to multiples of `10`, allocating explicit routing corridors between rows/columns, and distributing edge ports (`exitX`/`exitY`/`entryX`/`entryY`) evenly per side:
  - **`context`**: 3-band trust-boundary layout (External Callers → Target System → External Dependencies/Systems).
  - **`containers`**: Tiered swimlane/container matrix separating External, Edge/Ingress, Control Plane, Data Plane, Observability, and State/Origins with reserved inter-column and inter-row orthogonal corridors.
  - **`sequence`**: Deterministic horizontal lifeline layout, vertical time-step spacing, activation bars, and labeled sync/async/return messages grouped by lifecycle phase (e.g., Startup, Request Flow, Config Reload).
  - **`deployment`**: Nested cluster/zone/VPC/subnet/pod/container/network topology derived from `Dockerfile`, `docker-compose`, Kubernetes manifests, Terraform/OpenTofu `.tf` modules and bindings, and service listeners.
- **Strict Geometry Validator** (runs before writing output; unlike shallow metadata validators, it performs real computational geometry):
  - Rejects any sibling node bounding-box overlap (including reserved `LabelRect` regions beneath icon tiles).
  - Rejects any orthogonal edge segment that passes through the interior of an unrelated vertex bounding box.
  - Verifies container/swimlane bounding boxes fully enclose their child nodes with header padding.
  - Computes and reports actual edge-crossing count and fails or triggers rerouting when corridors exceed acceptable thresholds.

### 6. Dual Renderer Module (`Renderer` — `.drawio` & Self-Rendered `.drawio.svg`)
- **`.drawio` output**: Clean, uncompressed multi-tab `<mxfile>` XML (one `<diagram>` tab per selected view) with stable semantic `id`s, `data-model-id`, `data-plane`, `data-role`, `data-provenance` (repo-relative JSON array), `data-commit`, semantic color palette, and an auto-generated Legend when 3+ roles appear.
- **`.drawio.svg` output**: Self-rendered pure-Go vector `<svg>` depicting containers, rounded shapes, crisp orthogonal rounded paths, arrowheads, multi-line text labels, and legends—with the full `<mxfile>` XML encoded inside the root `<svg content="...">` attribute. Single-view outputs render directly; multi-view outputs render stacked titled view panels cleanly on GitHub Markdown while preserving all `<diagram>` tabs inside the embedded `<mxfile>` XML for Draw.io editing.
- Output artifacts contain zero absolute filesystem paths and zero secrets.

### 7. Layout-Preserving Reconciler (`Syncer` — `drawctl sync`)
- Accepts an existing `.drawio` or `.drawio.svg` (extracting embedded `<mxfile>` XML and transparently reading both uncompressed and deflate-compressed `<diagram>` payloads).
- Matches nodes and edges by semantic `id` / `data-model-id`:
  - **Matched elements**: preserve manual `x/y/width/height`, manual waypoints, and custom user styles; refresh `data-provenance`, `data-commit`, and unchanged source labels (flagging manual label conflicts rather than silently clobbering them).
  - **Added elements**: placed cleanly in a non-overlapping staging band relative to their target container/tier.
  - **Removed elements**: retained and visually marked as stale/faded for human review by default; deleted only when `--prune` is explicitly passed.

### 8. Zero-LLM Drift Checker (`Checker` — `drawctl check`)
- Reads embedded `data-provenance` and `data-commit` from `.drawio` or `.drawio.svg` (works completely offline with zero API keys).
- Checks every provenance path against the target repository:
  - Deleted, renamed, or missing paths → broken provenance error.
  - Newly added top-level entrypoints or deployable manifests/services not referenced by any node → coverage drift warning (fails under `--strict`).
  - Optional git-diff age/churn summary comparing `data-commit` against current `HEAD`.
- Returns deterministic exit codes:
  - `0`: clean (no broken provenance; no strict drift failures)
  - `1`: drift or broken provenance detected
  - `2`: invalid CLI usage, unreadable file, or malformed diagram XML

### 9. Configuration & CLI Surface
- **Layered precedence (highest to lowest):**
  1. CLI flags (`--...`)
  2. Environment variables (`DRAWCTL_*`, `GEMINI_API_KEY`, `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`)
  3. Repo config file (`drawctl.yaml` or `.drawctl.yaml`, or explicit `--config <path>`)
  4. User config file (`~/.config/drawctl/config.yaml`)
  5. Built-in defaults
- **Single declarative repo config (`drawctl.yaml`):**

```yaml
output: docs/architecture
types: [context, containers, sequence, deployment]
extract:
  exclude: ["mocks/**", "testdata/**", "vendor/**"]
  terraform_detail: compact # compact (promote bindings to labeled edges/zones) | full (explicit binding nodes)
llm:
  provider: gemini
  model: gemini-2.5-pro
  # base_url: http://localhost:11434/v1
sync:
  prune: false
check:
  strict: true
```

- **Strict config validation:**
  - Unknown keys in `drawctl.yaml` fail fast (exit code `2`) to prevent silent typos.
  - **Secret safety:** API keys must come from environment variables (`GEMINI_API_KEY`, `ANTHROPIC_API_KEY`, `OPENAI_API_KEY`), never from repo-level config files—reject any `api_key` field inside repo `drawctl.yaml` with exit code `2` so secrets cannot be accidentally committed.
- **Global flag:** `--config <path>` (overrides automatic `drawctl.yaml` / `.drawctl.yaml` discovery).
- **Commands:**
  - `drawctl extract [path|github-or-gitlab-url] [--ref <ref>] [--detail compact|full] [-o facts.json]` — resolve local path or public GitHub/GitLab repo URL and emit deterministic `RepoFacts` JSON.
  - `drawctl render <ir.json> [-o prefix] [--types context,containers,sequence,deployment]` — validate IR, solve layout, run geometry checks, and emit `<prefix>.drawio` + `<prefix>.drawio.svg`.
  - `drawctl generate [path|github-or-gitlab-url] [--ref <ref>] [-o prefix] [--types ...] [--provider ...] [--model ...]` — full headless closed-loop pipeline (`extract` → LLM `synthesize` + repair → `sync` if output exists → `render`).
  - `drawctl sync <existing.drawio|.drawio.svg> <ir.json> [-o out] [--prune]` — reconcile updated IR into an existing manually edited diagram without losing layout.
  - `drawctl check <diagram.drawio|.drawio.svg> [--repo .] [--strict]` — zero-LLM CI/local provenance and drift gate.
  - `drawctl version [--json]` (or `--version` / `-v`) — print version, commit SHA, build date, Go version, and platform (`-ldflags` or `runtime/debug.ReadBuildInfo()`).

## Testing Decisions

### Principles
- Test **external observable behavior only**—never private helper internals or brittle byte-for-byte SVG formatting diffs.
- Run all unit and integration tests offline and deterministically with `go test -race ./...`.

### Proposed High-Level Test Seams
1. **Primary Seam — Core Pipeline / CLI Black-Box Seam**
   - Exercise `extract`, `render`, `sync`, and `check` against small multi-artifact fixture repositories (Go + TypeScript + Protobuf + `Dockerfile` + `docker-compose` + Kubernetes YAML + Terraform `.tf` modules, resources, IAM attachments, security-group rules, and route-table associations) and golden `drawctl/ir/v1` specs.
   - **Secret-Leakage Redline Test**: plant unique canary values inside fixture `.env`, `*.tfvars`, `*.tfstate`, `*.pem`, Kubernetes `kind: Secret` `data`/`stringData`, and Terraform `variable { sensitive = true, default = "<canary>" }`—assert that `RepoFacts`, `DiagramIR`, `.drawio`, and `.drawio.svg` **do** include the secret names, sensitivity flags, and consumer edges while containing **zero occurrences** of any canary value.
   - Test remote GitHub/GitLab URL resolution **offline** via local bare Git repositories and/or `httptest` archive endpoints (no live internet required in `go test -race ./...`), asserting `--ref` resolution, temp-directory cleanup on success and error, exact commit SHA stamping, and zero temp-path leakage in `provenance`.
   - Assert on: deterministic `RepoFacts` JSON (repo-relative paths, commit SHA, test/mock demotion), layered config precedence (`--` flag > env var > `drawctl.yaml` > user config > defaults), unknown-key failure and exit-code-`2` rejection of `api_key` inside repo `drawctl.yaml`, valid `.drawio` XML and `.drawio.svg` XML (verifying the root SVG `content` attribute round-trips back to identical `<mxfile>` views), geometry validator results (`0` overlaps, `0` edge-through-box intersections, valid containment), preservation of hand-mutated `mxGeometry` coordinates and custom styles across `sync`, and exact `check` exit codes (`0`/`1`/`2`) when fixture files are moved, deleted, or newly added.
2. **LLM Boundary Seam — `Completer` / Local `httptest` Server**
   - Test `Synthesizer` and `drawctl generate` by scripting a local `httptest` server (or fake `Completer`) that intentionally returns malformed JSON or hallucinated provenance paths on turn 1 and corrected IR on turn 2.
   - Assert that validation catches the error, sends structured diagnostics back to the provider, succeeds on repair, and fails cleanly with a non-zero exit code when repair attempts are exhausted.

### External OSS Benchmark Suite
- Rather than tuning against a single repository, validate `drawctl` across a diverse benchmark suite of external **public GitHub and GitLab Systems & DevOps repositories** spanning Go daemons/CLIs, TypeScript infrastructure/tooling repos, Protobuf/gRPC services, Docker/Compose/Kubernetes stacks, and Terraform/OpenTofu infrastructure modules.
- For each benchmark repo, verify that `drawctl` filters out noise packages (`mocks`, tests), separates Control Plane vs. Data Plane, emits both `.drawio` and `.drawio.svg` with zero box overlaps and zero edge-through-box intersections, keeps provenance strictly repo-relative, and passes `drawctl check` with exit code `0`.

## Out of Scope

- **Private-repository authentication (OAuth/SSO flows) and non-GitHub/GitLab git forges** in v1 (*public* GitHub and GitLab repository URLs **are** in scope for v1; private repos can still be extracted locally after cloning).
- **Phase 2 hosted Web Catalog UI, database/object caching, and public HTTP API server** (the Go core packages are designed for in-process reuse, but hosting/web UI wait for Phase 2).
- **Phase 3 Team/Enterprise commercial layer** (hosted private-repo GitHub/GitLab PR diff bot, multi-repo org-level stitching, Confluence/Notion/Backstage auto-sync, architecture policy-as-code gates, and signed audit/compliance packs).
- **Deep AST parsers for Python, Rust, Java, and C/C++** in v1 (deferred to v1.1+; only generic directory/manifest fallback applies in v1).
- **CI workflow YAML extractors and live `terraform.tfstate` / `*.tfvars` ingestion** in v1 (deferred to v1.1; declarative `.tf` parsing **is** in scope for v1).
- **External rendering/layout binaries** (Graphviz `dot`, Electron `draw.io`, headless Chromium) or CGO bindings (`tree-sitter`).
- **Additional export formats** (Mermaid, PNG, PDF, PPTX, interactive HTML storybooks) in v1.

## Further Notes

- **Phase 2 readiness:** Because `Extractor`, `Synthesizer`, `LayoutEngine`, `Validator`, `Renderer`, `Syncer`, and `Checker` live in reusable Go packages—and remote public GitHub/GitLab source resolution is already built into `Extractor`—the future Web Catalog backend only needs to add `(repo, commitSHA, types)` caching, rate limiting / BYOK handling, and an HTTP handler wrapping the exact same pipeline.
- **Secondary export renderers (v1.1 / Phase 2):** `.drawio` and `.drawio.svg` remain the flagship formats. **Mermaid (`.mmd`)** (for lightweight inline PR comments and issues) and **PNG / PDF** (for slides and audit packs) plug in cleanly as additional `Renderer` implementations over the exact same `DiagramIR` (no D2 planned).
- **Phase 3 open-core commercialization roadmap (not built in Phase 1):**
  - *Funnel:* Keep the Phase 1 MIT CLI/engine and Phase 2 public OSS Web Catalog completely free and uncrippled to earn architect trust and bottom-up adoption.
  - *Team SaaS (private repos):* Hosted GitHub/GitLab App providing automated **PR architecture visual diffs** (flagging new ingress ports, IAM/security-group bindings, and secret consumers), **multi-repo org stitching** (unifying dozens of Go/TS services and Terraform repos into one map), and **Confluence / Notion / Backstage auto-sync**.
  - *Enterprise / Self-Hosted Compliance Pack:* VPC/air-gapped deployment wired to customer AWS Bedrock / GCP Vertex / Azure OpenAI (zero code leaves the customer network), **architecture policy-as-code CI gates**, signed commit-pinned **SOC 2 / ISO 27001 / HIPAA audit snapshots**, and SSO/RBAC.
  - *Design implication for Phase 1:* Do not build any Phase 3 features now—simply keep `RepoFacts`, `DiagramIR` (with `repo` and `commit` metadata), `Renderer`, `Syncer`, and `Checker` cleanly modular so multi-repo stitching and hosted bots plug in later without rewriting the core.
- **Next step after spec approval:** Break Phase 1 into thin vertical implementation slices (e.g., via `/to-tickets`) and build test-first starting with the `DiagramIR` contract + `Renderer` + strict `Validator` vertical slice, followed by `Extractor` (local + public GitHub/GitLab URL resolution, validated across the external OSS benchmark suite), `sync`/`check`, `Synthesizer`, and the bundled `SKILL.md` plugin.
