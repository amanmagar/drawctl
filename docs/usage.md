# `drawctl` Usage Guide

Practical guide to installing `drawctl`, generating editable Draw.io diagrams (with or without an LLM API key), authoring `drawctl/ir/v1` specs with cloud/IaC icons, and keeping diagrams accurate in CI.

For exact flag, config, and exit-code specifications, see the [Commands & Configuration Reference](commands.md).

---

## 1. Installation

### Option A — `go install` (Go `>= 1.25`)

```bash
CGO_ENABLED=0 go install github.com/amanmagar/drawctl/cmd/drawctl@latest
drawctl version
```

### Option B — Prebuilt Static Binary (GitHub Releases)

Download the archive for your OS/architecture (`darwin`, `linux`, `windows` × `amd64`, `arm64`) and verify against `checksums.txt` from [GitHub Releases](https://github.com/amanmagar/drawctl/releases):

```bash
# Example (Linux amd64)
curl -sSL https://github.com/amanmagar/drawctl/releases/latest/download/drawctl_0.1.0_linux_amd64.tar.gz \
  | tar -xz drawctl
sudo install -m 0755 drawctl /usr/local/bin/drawctl
drawctl --version
```

### Option C — Build From Source

```bash
git clone https://github.com/amanmagar/drawctl.git
cd drawctl
CGO_ENABLED=0 go build -o drawctl ./cmd/drawctl
```

### Option D — Bundled Agent Plugin / Skill

This repository ships `plugin.json` and [`skills/drawctl/SKILL.md`](../skills/drawctl/SKILL.md):

- **Antigravity:** Reference this repository's `plugin.json` and `skills/drawctl/SKILL.md` with `drawctl` on `PATH`.
- **Claude Code / Cursor / Codex:** Copy or symlink `skills/drawctl/SKILL.md` into your skills directory (e.g., `.claude/skills/drawctl/SKILL.md` or `~/.codex/skills/drawctl/SKILL.md`).

---

## 2. Workflow 1 — Zero-API-Key Agent Workflow

AI coding agents can generate full architecture diagrams using their own model subscription—no `GEMINI_API_KEY`, `ANTHROPIC_API_KEY`, or `OPENAI_API_KEY` required:

1. **Extract ground-truth facts** (compact JSON, secret-redacted, repo-relative paths):
   ```bash
   drawctl extract . -o /tmp/facts.json
   ```
2. **Synthesize semantic `drawctl/ir/v1` JSON** grounded strictly in `/tmp/facts.json` (the agent follows `skills/drawctl/SKILL.md` and never hand-computes pixel coordinates).
3. **Render dual editable artifacts** (`.drawio` + `.drawio.svg`) with strict geometry validation:
   ```bash
   drawctl render /tmp/arch.ir.json -o docs/architecture
   ```
4. **Verify provenance and coverage offline**:
   ```bash
   drawctl check docs/architecture.drawio.svg --repo . --strict
   ```

---

## 3. Workflow 2 — Headless Terminal & CI (`drawctl generate`)

Use `drawctl generate` when running in CI, terminals, or batch jobs without an interactive coding agent.

### Cloud LLM Providers

```bash
# Gemini (default)
export GEMINI_API_KEY="..."
drawctl generate . -o docs/architecture --types context,containers,sequence,deployment

# Anthropic
export ANTHROPIC_API_KEY="..."
drawctl generate . --provider anthropic -o docs/architecture

# OpenAI
export OPENAI_API_KEY="..."
drawctl generate . --provider openai -o docs/architecture
```

### Local Models (Ollama / OpenAI-Compatible)

```bash
drawctl generate . \
  --provider ollama \
  --model qwen2.5-coder:32b \
  --base-url http://localhost:11434/v1 \
  -o docs/architecture
```

### Remote GitHub, GitLab, Terraform & OpenTofu Registry URLs

No manual `git clone` required—`drawctl` shallow-fetches into an isolated temp directory, stamps the resolved commit SHA, and cleans up automatically:

```bash
# GitHub pinned to a branch/tag/SHA
drawctl extract https://github.com/gohugoio/hugo --ref master -o /tmp/hugo.facts.json

# GitLab (including nested subgroups)
drawctl extract https://gitlab.com/org/group/service --ref main -o /tmp/svc.facts.json

# Terraform Registry module
drawctl extract https://registry.terraform.io/modules/Azure/avm-res-network-virtualnetwork/azurerm/latest \
  -o /tmp/vnet.facts.json

# OpenTofu Registry module
drawctl extract https://registry.opentofu.org/modules/terraform-aws-modules/eks/aws/latest \
  -o /tmp/eks.facts.json
```

---

## 4. Workflow 3 — Authoring `drawctl/ir/v1` JSON

`drawctl` separates **architecture semantics** (IR JSON) from **geometry** (deterministic layout solvers, orthogonal corridor router, and validator).

### Minimal Example

```json
{
  "schema": "drawctl/ir/v1",
  "metadata": {
    "title": "edge-gateway",
    "repo": "github.com/acme/edge-gateway",
    "commit": "a1b2c3d4"
  },
  "views": [
    {
      "type": "containers",
      "title": "Runtime Architecture",
      "nodes": [
        {
          "id": "client",
          "label": "External Client",
          "role": "client",
          "plane": "external"
        },
        {
          "id": "ingress",
          "label": "gRPC Ingress",
          "sublabel": "TLS termination",
          "role": "gateway",
          "plane": "edge",
          "provenance": ["cmd/gateway/main.go"]
        },
        {
          "id": "worker",
          "label": "Dispatch Worker",
          "role": "worker",
          "plane": "data",
          "provenance": ["internal/worker"]
        }
      ],
      "edges": [
        {
          "id": "e_in",
          "source": "client",
          "target": "ingress",
          "label": "gRPC TLS",
          "protocol": "grpc",
          "kind": "data"
        },
        {
          "id": "e_q",
          "source": "ingress",
          "target": "worker",
          "label": "Enqueue job",
          "kind": "async"
        }
      ]
    }
  ]
}
```

### Selecting View Types (`view.type`)

| View Type | Layout Solver | Best For |
| :--- | :--- | :--- |
| `context` | 3-band trust boundary (External Callers → Target System → External Dependencies) | Executive / onboarding overview |
| `containers` | Tiered swimlanes (External, Edge/Ingress, Control Plane, Data Plane, State/Origins, Observability) | Service & package runtime architecture |
| `sequence` | Horizontal lifelines, vertical time steps, activation bars, lifecycle phases (`steps[]`) | Startup, request flow, and config reload traces |
| `deployment` | Nested boundary topology (`vpc`, `subnet`, `cluster`, `zone`, `parent` nesting) | Cloud IaC, Terraform, Docker Compose, and Kubernetes |

### Allowed Enum Values

- **`node.plane`:** `external`, `edge`, `control`, `data`, `state`, `observability`
- **`node.role`:** `client`, `external`, `boundary`, `ingress`, `gateway`, `controller`, `service`, `worker`, `store`, `database`, `secret_store`, `observer`, `zone`, `vpc`, `subnet`, `cluster`
- **`edge.kind`:** `data`, `control`, `async`, `config`, `observe`, `sync`, `return`

### Cloud & IaC Icons (`node.icon`)

Set `node.icon` to render pure `60×60` cloud/IaC service icons (labels underneath, with collision-protected `LabelRect` bounds) and corner-badged boundary group frames. Both canonical IDs and raw Terraform resource types are accepted:

| Provider | Canonical IDs (selected) | Container / Group Frames | Example Terraform Type Aliases |
| :--- | :--- | :--- | :--- |
| **AWS (`aws4`)** | `aws:client`, `aws:users`, `aws:eks`, `aws:ecs`, `aws:fargate`, `aws:ec2`, `aws:asg`, `aws:lambda`, `aws:batch`, `aws:iam`, `aws:role`, `aws:kms`, `aws:secrets_manager`, `aws:security_group`, `aws:waf`, `aws:shield`, `aws:cognito`, `aws:elb`, `aws:alb`, `aws:nlb`, `aws:igw`, `aws:nat`, `aws:endpoint`, `aws:route53`, `aws:cloudfront`, `aws:api_gateway`, `aws:route_table`, `aws:transit_gateway`, `aws:sqs`, `aws:sns`, `aws:eventbridge`, `aws:cloudwatch`, `aws:ssm`, `aws:cloudtrail`, `aws:xray`, `aws:rds`, `aws:aurora`, `aws:dynamodb`, `aws:elasticache`, `aws:kinesis`, `aws:msk`, `aws:s3`, `aws:efs`, `aws:ebs`, `aws:fsx`, `aws:backup` | `aws:cloud`, `aws:region`, `aws:account`, `aws:az`, `aws:vpc`, `aws:public_subnet`, `aws:private_subnet`, `aws:security_group` | `aws_eks_cluster`, `aws_vpc`, `aws_subnet`, `aws_iam_role`, `aws_kms_key`, `aws_s3_bucket`, `aws_db_instance`, `module.kms` |
| **Azure (`azure2`)** | `azure:client`, `azure:aks`, `azure:vm`, `azure:functions`, `azure:app_service`, `azure:container_app`, `azure:peering`, `azure:route_table`, `azure:nat`, `azure:bastion`, `azure:private_endpoint`, `azure:private_dns`, `azure:public_ip`, `azure:vnet_gateway`, `azure:nsg`, `azure:ddos`, `azure:firewall`, `azure:lb`, `azure:app_gateway`, `azure:frontdoor`, `azure:dns`, `azure:key_vault`, `azure:lock`, `azure:policy`, `azure:storage`, `azure:postgres`, `azure:sql`, `azure:cosmos`, `azure:redis`, `azure:service_bus`, `azure:event_hub`, `azure:diagnostics`, `azure:monitor`, `azure:log_analytics`, `azure:app_insights`, `azure:entra` | `azure:subscription`, `azure:resource_group`, `azure:vnet`, `azure:subnet` | `azurerm_virtual_network`, `azurerm_subnet`, `azurerm_kubernetes_cluster`, `azurerm_key_vault`, `azurerm_network_security_group` |
| **GCP** | `gcp:client`, `gcp:gke`, `gcp:node_pool`, `gcp:fleet`, `gcp:artifact_registry`, `gcp:compute`, `gcp:cloud_run`, `gcp:functions`, `gcp:router`, `gcp:lb`, `gcp:dns`, `gcp:storage`, `gcp:firewall`, `gcp:iam`, `gcp:kms`, `gcp:sql`, `gcp:redis`, `gcp:pubsub`, `gcp:logs` | `gcp:project`, `gcp:vpc`, `gcp:subnet` | `google_container_cluster`, `google_compute_network`, `google_compute_subnetwork`, `google_service_account`, `google_kms_crypto_key` |
| **Kubernetes** | `k8s:deploy`, `k8s:sts`, `k8s:ds`, `k8s:svc`, `k8s:ing`, `k8s:secret`, `k8s:cm`, `k8s:pvc`, `k8s:pv`, `k8s:sa`, `k8s:role`, `k8s:c_role`, `k8s:netpol`, `k8s:cronjob`, `k8s:job`, `k8s:pod`, `k8s:node`, `k8s:control_plane`, `k8s:api`, `k8s:etcd`, `k8s:hpa` | `k8s:cluster`, `k8s:ns` | `kubernetes_deployment`, `kubernetes_service`, `kubernetes_ingress`, `kubernetes_secret`, `kubernetes_namespace` |
| **IaC & Edge** | `terraform`, `opentofu`, `helm`, `karpenter`, `cloudflare:tunnel`, `cloudflare:dns`, `cloudflare:waf`, `cloudflare:worker`, `cloudflare:r2`, `cloudflare:d1` | `terraform` | `helm_release`, `cloudflare_zero_trust_tunnel_cloudflared`, `cloudflare_r2_bucket` |

See real rendered examples in [`examples/README.md`](../examples/README.md).

---

## 5. Workflow 4 — Day-2 Sync & CI Drift Gate

### Polishing & Preserving Manual Layout (`drawctl sync`)

1. Open `docs/architecture.drawio` (or `docs/architecture.drawio.svg`) in **Draw.io Desktop**, [app.diagrams.net](https://app.diagrams.net), or VS Code (`hediet.vscode-drawio`).
2. Move boxes, adjust edge waypoints, or refine colors/labels and save.
3. After code changes, reconcile updated IR without losing your manual layout:
   ```bash
   drawctl sync docs/architecture.drawio /tmp/arch-v2.ir.json
   ```
   - Matched nodes keep your coordinates, waypoints, and styles.
   - New nodes land in a non-overlapping staging band.
   - Removed nodes turn faded/stale for review (add `--prune` to delete them immediately).
   - Manual label edits that conflict with source changes are preserved and reported on `stderr` with `conflict:`.

### Gating Pull Requests With Zero LLM Cost (`drawctl check`)

Add a fast offline step to GitHub Actions (see this repo's own [`.github/workflows/ci.yml`](../.github/workflows/ci.yml)):

```yaml
- name: Verify architecture diagram provenance & drift
  run: drawctl check docs/architecture.drawio.svg --repo . --strict
```

`drawctl check` runs in milliseconds with no API keys, failing with exit code `1` if any `data-provenance` path is deleted/moved or if a new entrypoint, service, or workload isn't represented in the diagram.
