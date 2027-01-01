---
name: drawctl
description: Generate, render, sync, and verify editable Draw.io (.drawio and .drawio.svg) systems, cloud-native, and DevOps architecture diagrams using drawctl without API keys or manual mxCell coordinate math.
---

# drawctl Agent Workflow

Use `drawctl` to produce accurate, editable `.drawio` and self-rendered `.drawio.svg` architecture diagrams grounded strictly in repository code and infrastructure manifests.

**Critical rule:** NEVER hand-compute raw `<mxCell>` coordinates or `<mxGeometry>` XML. Always author semantic `drawctl/ir/v1` JSON and let `drawctl render` or `drawctl sync` solve orthogonal routing, swimlanes, and geometry validation deterministically.

If `drawctl` is not on `PATH`, run it from the repository via `go run ./cmd/drawctl ...` (requires Go, `CGO_ENABLED=0`, zero Graphviz/Electron).

## Step 1: Extract Deterministic Repository Facts

Run `drawctl extract` against a local directory or a public GitHub/GitLab URL:

```bash
drawctl extract . -o /tmp/facts.json
# Or inspect a remote repository at a specific branch, tag, or commit SHA:
drawctl extract https://github.com/owner/repo --ref main -o /tmp/facts.json
# Include explicit Terraform IAM/SG/route binding nodes when auditing infra:
drawctl extract . --detail full -o /tmp/facts.json
```

What `RepoFacts` gives you:
- Exact `repo`, `commit` SHA, `languages`, `modules`, `packages`, `entrypoints`, `services`, `interfaces`, `dependencies`, `listeners`, `dialers`, `workloads` (Dockerfile, Compose, Kubernetes), `terraform` (`.tf` providers, modules, resources, bindings), and metadata-only `secrets`.
- Automatic demotion of tests and mocks (`demoted: true`, counted in `summary.demoted_test_packages` / `summary.demoted_mock_packages`)—exclude demoted items from primary architectural nodes.
- Strictly repo-relative POSIX paths (never absolute or temp paths).

## Step 2: Author Semantic `drawctl/ir/v1` JSON

Create an IR JSON file (e.g., `/tmp/arch.ir.json`) with one or more views (`context`, `containers`, `sequence`, `deployment`):

```json
{
  "schema": "drawctl/ir/v1",
  "metadata": {
    "title": "Service Architecture",
    "repo": "<copy from RepoFacts.repo>",
    "commit": "<copy from RepoFacts.commit>"
  },
  "views": [
    {
      "type": "containers",
      "title": "Runtime Architecture",
      "nodes": [
        {
          "id": "api_client",
          "label": "API Client",
          "sublabel": "External Caller",
          "role": "external",
          "plane": "external"
        },
        {
          "id": "gateway_boundary",
          "label": "Gateway Service",
          "role": "container",
          "plane": "edge",
          "provenance": ["cmd/gateway"]
        },
        {
          "id": "http_ingress",
          "label": "HTTP/gRPC Ingress",
          "sublabel": ":8443 TLS",
          "role": "ingress",
          "plane": "edge",
          "parent": "gateway_boundary",
          "provenance": ["cmd/gateway/main.go", "internal/ingress"]
        },
        {
          "id": "control_reconciler",
          "label": "Policy Controller",
          "sublabel": "Config & routing state",
          "role": "controller",
          "plane": "control",
          "provenance": ["internal/controller"]
        },
        {
          "id": "worker_pool",
          "label": "Data Worker Pool",
          "sublabel": "Stream execution",
          "role": "worker",
          "plane": "data",
          "provenance": ["internal/worker"]
        },
        {
          "id": "postgres_store",
          "label": "PostgreSQL",
          "sublabel": "Primary state",
          "role": "database",
          "plane": "state",
          "provenance": ["deploy/k8s/postgres.yaml"]
        },
        {
          "id": "metrics_exporter",
          "label": "Prometheus Metrics",
          "sublabel": "/metrics",
          "role": "observer",
          "plane": "observability",
          "provenance": ["internal/telemetry"]
        }
      ],
      "edges": [
        {
          "id": "client_to_ingress",
          "source": "api_client",
          "target": "http_ingress",
          "label": "HTTPS / gRPC",
          "protocol": "https",
          "kind": "data"
        },
        {
          "id": "controller_to_worker",
          "source": "control_reconciler",
          "target": "worker_pool",
          "label": "Push routing config",
          "protocol": "internal",
          "kind": "control"
        },
        {
          "id": "ingress_to_worker",
          "source": "http_ingress",
          "target": "worker_pool",
          "label": "Dispatch task",
          "protocol": "grpc",
          "kind": "async"
        },
        {
          "id": "worker_to_db",
          "source": "worker_pool",
          "target": "postgres_store",
          "label": "Read/Write state",
          "protocol": "postgres",
          "kind": "data"
        },
        {
          "id": "worker_to_metrics",
          "source": "worker_pool",
          "target": "metrics_exporter",
          "label": "Export counters",
          "protocol": "prometheus",
          "kind": "observe"
        }
      ],
      "steps": []
    }
  ]
}
```

### Planes (`node.plane`)
Separate system responsibilities clearly across the 6 planes:
- `external` — outside callers, third-party SaaS/APIs, upstream/downstream external systems (may omit `provenance`).
- `edge` — ingress controllers, API gateways, load balancers, TLS terminators, proxies.
- `control` — control planes, schedulers, reconcilers, config/policy engines, secret managers.
- `data` — data planes, request handlers, execution workers, pipelines, brokers.
- `state` — databases, object storage, caches, persistent volumes, stateful origins.
- `observability` — metrics, tracing, structured logging, audit sinks.

### Edge & Sequence Step Kinds (`edge.kind` / `step.kind`)
- `data` — primary payload/request traffic
- `control` — control-plane commands, reconciliation, policy push
- `async` — queues, streams, pub/sub, background jobs
- `config` — configuration, env, or secret-reference wiring
- `observe` — telemetry, metrics, logs, traces
- `sync` — synchronous call (especially in `sequence` views)
- `return` — response/ack return path (dashed in `sequence` views)

### Common Node Roles (`node.role`)
`external`, `client`, `gateway`, `ingress`, `proxy`, `service`, `control`, `controller`, `worker`, `queue`, `broker`, `database`, `store`, `cache`, `secret_store`, `observer`, `container`, `boundary`, `vpc`, `subnet`, `cluster`, `namespace`, `zone`.

### Optional Cloud & IaC Icons (`node.icon`)
Set `"icon"` on IaC, cloud, and Kubernetes nodes to render **pure 60×60 cloud reference icons** (with labels below) and **corner-badged group frames** in both `.drawio` and `.drawio.svg`:
- **AWS**: `aws:cloud`, `aws:region`, `aws:vpc`, `aws:public_subnet`, `aws:private_subnet`, `aws_eks_cluster`, `aws_eks_node_group`, `aws_autoscaling_group`, `aws_eks_fargate_profile`, `aws_ec2`, `aws_lambda_function`, `aws_security_group`, `aws_iam_role`, `aws_kms_key`, `aws_secretsmanager_secret`, `aws_sqs_queue`, `aws_cloudwatch_event_rule`, `aws_cloudwatch_log_group`, `aws_rds_cluster`, `aws_s3_bucket`, `aws:client`.
- **Azure / GCP / K8s / Cloudflare / IaC**: `azurerm_kubernetes_cluster`, `azurerm_virtual_network`, `azurerm_subnet`, `azurerm_key_vault`, `google_container_cluster`, `google_compute_network`, `k8s:deploy`, `k8s:svc`, `k8s:pod`, `k8s:ns`, `cloudflare_tunnel`, `helm`, `karpenter`, `terraform`.

### Sequence View Format (`type: "sequence"`)
Declare participant `nodes` (and optional `edges: []`) plus ordered `steps`:
```json
{
  "type": "sequence",
  "title": "Request Lifecycle",
  "nodes": [
    {"id": "client", "label": "Client", "role": "external", "plane": "external"},
    {"id": "api", "label": "API Server", "role": "ingress", "plane": "edge", "provenance": ["cmd/api"]},
    {"id": "db", "label": "Database", "role": "database", "plane": "state", "provenance": ["internal/store"]}
  ],
  "edges": [],
  "steps": [
    {"order": 1, "phase": "Startup", "from": "api", "to": "db", "label": "Migrate & ping", "protocol": "sql", "kind": "control"},
    {"order": 2, "phase": "Request Flow", "from": "client", "to": "api", "label": "POST /v1/jobs", "protocol": "https", "kind": "sync"},
    {"order": 3, "phase": "Request Flow", "from": "api", "to": "db", "label": "Insert job", "protocol": "sql", "kind": "data"},
    {"order": 4, "phase": "Request Flow", "from": "api", "to": "client", "label": "202 Accepted", "protocol": "https", "kind": "return"}
  ]
}
```

### Strict Rules & Readability Caps
- **IDs:** Lowercase slug `^[a-z][a-z0-9_-]*$`, unique within the view, NEVER `"0"` or `"1"`, and edge IDs must not collide with node IDs.
- **Provenance:** Every non-`external` node MUST have `provenance` containing >= 1 repo-relative POSIX path copied verbatim from `RepoFacts` (never invent paths or use local `/Users/...` or `/tmp/...` paths).
- **Readability caps:**
  - `context`, `containers`, `deployment` (compact): `<= 16` primary (leaf) nodes per view.
  - `deployment` (`--detail full`): `<= 40` primary nodes.
  - `sequence`: `<= 12` lifelines and `<= 40` steps.

## Step 3: Render or Sync `.drawio` and `.drawio.svg`

For a new diagram (emits both `<prefix>.drawio` and `<prefix>.drawio.svg`):
```bash
drawctl render /tmp/arch.ir.json -o docs/architecture
# Or select specific tabs:
drawctl render /tmp/arch.ir.json -o docs/architecture --types context,containers,sequence,deployment
```

If a `.drawio` or `.drawio.svg` diagram already exists and has manual architect edits, preserve coordinates and custom styles with `sync`:
```bash
drawctl sync docs/architecture.drawio /tmp/arch.ir.json
# Add --prune to delete removed elements instead of marking them stale:
drawctl sync docs/architecture.drawio /tmp/arch.ir.json --prune
```

If `drawctl render` or `drawctl sync` fails validation (schema, provenance, or geometry overlap/crossing error), read the structured diagnostic output, fix the IR JSON, and re-run.

## Step 4: Verify Offline with `drawctl check`

Verify that every embedded `data-provenance` path resolves cleanly in the target repo and check for uncovered entrypoints/services/workloads:
```bash
drawctl check docs/architecture.drawio.svg --repo . --strict
```
- Exit `0`: clean (all provenance paths valid; no uncovered drift under `--strict`)
- Exit `1`: broken provenance or strict drift detected
- Exit `2`: invalid CLI usage, config error, or malformed diagram

## Secret Safety Guardrails

- `drawctl` never opens `.env`, `.env.*`, `*.tfvars`, `*.tfvars.json`, `*.tfstate`, `*.tfstate.*`, `*.pem`, or `*.key`.
- Kubernetes `Secret` and Terraform `sensitive = true` variables only expose metadata (secret names, key names, consumer edges), never secret values.
- Never place `api_key` in `drawctl.yaml` or `.drawctl.yaml`, and never paste secret values into node labels or sublabels.
- Clean up temporary `/tmp/*.json` scratch files before finishing if created inside the workspace (prefer `/tmp`).
