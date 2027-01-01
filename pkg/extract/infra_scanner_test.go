package extract_test

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/pkg/extract"
	"github.com/amanmagar/drawctl/pkg/facts"
)

func TestInfraScanners_K8sRepoFixture(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	fixtureDir := filepath.Join("testdata", "k8srepo")
	opts := extract.ExtractOptions{
		Now: "2026-12-28T14:00:00Z",
	}

	rf, err := extract.Extract(ctx, fixtureDir, opts)
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}
	rf2, err := extract.Extract(ctx, fixtureDir, opts)
	if err != nil {
		t.Fatalf("second Extract failed: %v", err)
	}

	b1, err := json.MarshalIndent(rf, "", "  ")
	if err != nil {
		t.Fatalf("json.MarshalIndent 1: %v", err)
	}
	b2, err := json.MarshalIndent(rf2, "", "  ")
	if err != nil {
		t.Fatalf("json.MarshalIndent 2: %v", err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("infra extraction is not deterministic:\n--- 1 ---\n%s\n--- 2 ---\n%s", string(b1), string(b2))
	}

	// Secret values inside k8s/stack.yaml must NEVER enter RepoFacts.
	rawJSON := string(b1)
	for _, forbidden := range []string{
		"YWRtaW4=",
		"K8S_PLAINTEXT_FIXTURE_SECRET_VALUE",
		"K8S_TOKEN_FIXTURE_SECRET_VALUE",
		"LS0tLS1CRUdJTi",
	} {
		if strings.Contains(rawJSON, forbidden) {
			t.Fatalf("RepoFacts leaked secret value %q:\n%s", forbidden, rawJSON)
		}
	}

	// 1. Dockerfile assertions (multi-stage + *.Dockerfile).
	if !slices.Contains(rf.Languages, "dockerfile") {
		t.Fatalf("expected dockerfile in Languages, got %v", rf.Languages)
	}
	if !slices.ContainsFunc(rf.Workloads, func(w facts.WorkloadFact) bool {
		return w.Name == "builder" && w.Kind == "dockerfile" && w.Image == "golang:1.23" && w.Path == "Dockerfile"
	}) {
		t.Fatalf("missing Dockerfile builder stage workload in %+v", rf.Workloads)
	}
	if !slices.ContainsFunc(rf.Workloads, func(w facts.WorkloadFact) bool {
		return w.Name == "runtime" &&
			w.Kind == "dockerfile" &&
			w.Image == "gcr.io/distroless/static:nonroot" &&
			slices.Contains(w.Ports, "8080") &&
			slices.Contains(w.Ports, "9090/udp") &&
			slices.Contains(w.DependsOn, "builder") &&
			w.Path == "Dockerfile"
	}) {
		t.Fatalf("missing Dockerfile runtime stage workload in %+v", rf.Workloads)
	}
	if !slices.ContainsFunc(rf.Dependencies, func(d facts.DependencyEdge) bool {
		return d.From == "runtime" && d.To == "builder" && d.Kind == "docker_stage" && d.Path == "Dockerfile"
	}) {
		t.Fatalf("missing Dockerfile multi-stage dependency edge runtime->builder in %+v", rf.Dependencies)
	}
	if !slices.ContainsFunc(rf.Entrypoints, func(e facts.EntrypointFact) bool {
		return e.Kind == "container" && e.Path == "Dockerfile" && strings.Contains(e.Name, "/app/gateway --serve")
	}) {
		t.Fatalf("missing Dockerfile ENTRYPOINT/CMD EntrypointFact in %+v", rf.Entrypoints)
	}
	if !slices.ContainsFunc(rf.Workloads, func(w facts.WorkloadFact) bool {
		return w.Name == "worker" && w.Kind == "dockerfile" && w.Path == "docker/worker.Dockerfile" && slices.Contains(w.Ports, "5000")
	}) {
		t.Fatalf("missing docker/worker.Dockerfile workload in %+v", rf.Workloads)
	}

	// 2. Docker Compose assertions (docker-compose.yml + compose.override.yaml).
	if !slices.ContainsFunc(rf.Workloads, func(w facts.WorkloadFact) bool {
		return w.Name == "gateway" &&
			w.Kind == "compose_service" &&
			slices.Contains(w.Ports, "8080:8080") &&
			slices.Contains(w.Ports, "8443:8443/tcp") &&
			slices.Contains(w.Networks, "edge") &&
			slices.Contains(w.Networks, "backend") &&
			slices.Contains(w.DependsOn, "postgres") &&
			slices.Contains(w.DependsOn, "redis") &&
			slices.Contains(w.SecretRefs, "jwt_signing_key") &&
			slices.Contains(w.SecretRefs, "db_password")
	}) {
		t.Fatalf("missing compose gateway workload in %+v", rf.Workloads)
	}
	if !slices.ContainsFunc(rf.Workloads, func(w facts.WorkloadFact) bool {
		return w.Name == "postgres" &&
			w.Kind == "compose_service" &&
			slices.Contains(w.Volumes, "pgdata:/var/lib/postgresql/data")
	}) {
		t.Fatalf("missing compose postgres workload with volume in %+v", rf.Workloads)
	}
	if !slices.ContainsFunc(rf.Workloads, func(w facts.WorkloadFact) bool {
		return w.Name == "metrics" && w.Kind == "compose_service" && w.Path == "compose.override.yaml"
	}) {
		t.Fatalf("missing compose.override.yaml metrics workload in %+v", rf.Workloads)
	}
	if !slices.ContainsFunc(rf.Dependencies, func(d facts.DependencyEdge) bool {
		return d.From == "gateway" && d.To == "postgres" && d.Kind == "depends_on" && d.Path == "docker-compose.yml"
	}) {
		t.Fatalf("missing compose depends_on edge gateway->postgres in %+v", rf.Dependencies)
	}
	if !slices.ContainsFunc(rf.Secrets, func(sec facts.SecretRef) bool {
		return sec.Name == "db_password" &&
			sec.Kind == "compose_secret" &&
			sec.Sensitive &&
			slices.Contains(sec.Consumers, "gateway") &&
			slices.Contains(sec.Consumers, "worker") &&
			slices.Contains(sec.Consumers, "postgres")
	}) {
		t.Fatalf("missing compose secret db_password with consumers in %+v", rf.Secrets)
	}

	// 3. Kubernetes assertions (multi-doc --- stream + graceful Helm skip).
	wantK8sWorkloads := []struct {
		name string
		kind string
	}{
		{name: "api-gateway", kind: "k8s_deployment"},
		{name: "event-store", kind: "k8s_statefulset"},
		{name: "node-agent", kind: "k8s_daemonset"},
		{name: "db-migrate", kind: "k8s_job"},
		{name: "nightly-cleanup", kind: "k8s_cronjob"},
		{name: "api-gateway-svc", kind: "k8s_service"},
		{name: "public-ingress", kind: "k8s_ingress"},
		{name: "app-config", kind: "k8s_configmap"},
	}
	for _, wk := range wantK8sWorkloads {
		if !slices.ContainsFunc(rf.Workloads, func(w facts.WorkloadFact) bool {
			return w.Name == wk.name && w.Kind == wk.kind && w.Namespace == "prod"
		}) {
			t.Fatalf("missing k8s workload %+v in %+v", wk, rf.Workloads)
		}
	}

	// K8s Secret metadata-only check (keys present, values absent).
	if !slices.ContainsFunc(rf.Secrets, func(sec facts.SecretRef) bool {
		return sec.Name == "db-creds" &&
			sec.Kind == "k8s_secret" &&
			sec.Sensitive &&
			sec.Provider == "Opaque" &&
			slices.Contains(sec.Keys, "username") &&
			slices.Contains(sec.Keys, "password") &&
			slices.Contains(sec.Keys, "api_token") &&
			slices.Contains(sec.Consumers, "api-gateway") &&
			slices.Contains(sec.Consumers, "event-store") &&
			slices.Contains(sec.Consumers, "db-migrate")
	}) {
		t.Fatalf("missing k8s secret db-creds metadata/keys/consumers in %+v", rf.Secrets)
	}
	if !slices.ContainsFunc(rf.Secrets, func(sec facts.SecretRef) bool {
		return sec.Name == "tls-cert" &&
			sec.Kind == "k8s_secret" &&
			sec.Provider == "kubernetes.io/tls" &&
			slices.Contains(sec.Keys, "tls.crt") &&
			slices.Contains(sec.Keys, "tls.key") &&
			slices.Contains(sec.Consumers, "api-gateway") &&
			slices.Contains(sec.Consumers, "public-ingress")
	}) {
		t.Fatalf("missing k8s secret tls-cert in %+v", rf.Secrets)
	}

	// ExternalSecret, SecretStore, ClusterSecretStore.
	if !slices.ContainsFunc(rf.Secrets, func(sec facts.SecretRef) bool {
		return sec.Name == "ext-db-creds" && sec.Kind == "external_secret" && sec.Provider == "aws-secrets" && slices.Contains(sec.Keys, "password")
	}) {
		t.Fatalf("missing ExternalSecret ext-db-creds in %+v", rf.Secrets)
	}
	if !slices.ContainsFunc(rf.Secrets, func(sec facts.SecretRef) bool {
		return sec.Name == "aws-secrets" && sec.Kind == "secret_store" && sec.Provider == "aws"
	}) {
		t.Fatalf("missing SecretStore aws-secrets in %+v", rf.Secrets)
	}
	if !slices.ContainsFunc(rf.Secrets, func(sec facts.SecretRef) bool {
		return sec.Name == "vault-backend" && sec.Kind == "secret_store" && sec.Provider == "vault"
	}) {
		t.Fatalf("missing ClusterSecretStore vault-backend in %+v", rf.Secrets)
	}

	// Secret bindings, ConfigMap refs, Service selector, Ingress route.
	wantBindings := []struct {
		kind   string
		source string
		target string
	}{
		{kind: "secret_ref", source: "api-gateway", target: "db-creds"},
		{kind: "secret_ref", source: "api-gateway", target: "api-env-secret"},
		{kind: "secret_ref", source: "api-gateway", target: "tls-cert"},
		{kind: "config_ref", source: "api-gateway", target: "app-config"},
		{kind: "listener", source: "api-gateway-svc", target: "api-gateway"},
		{kind: "route", source: "public-ingress", target: "api-gateway-svc"},
	}
	for _, wb := range wantBindings {
		if !slices.ContainsFunc(rf.Bindings, func(b facts.BindingFact) bool {
			return b.Kind == wb.kind && b.Source == wb.source && b.Target == wb.target
		}) {
			t.Fatalf("missing binding %+v in %+v", wb, rf.Bindings)
		}
	}
}

func TestDockerScanner_VariantsAndLineContinuations(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	writeTestFile(t, filepath.Join(repo, "Dockerfile.api"), `
FROM golang:1.23 AS build
RUN go build -o /app ./cmd/api

FROM alpine:3.20
# comment inside dockerfile
COPY --from=build /app /usr/local/bin/app
EXPOSE 8080 \
       8443/tcp
ENTRYPOINT ["/usr/local/bin/app", \
            "--listen=:8080"]
`)

	rf, err := extract.Extract(context.Background(), repo, extract.ExtractOptions{
		Now: "2026-12-28T14:00:00Z",
	})
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}

	if !slices.ContainsFunc(rf.Workloads, func(w facts.WorkloadFact) bool {
		return w.Name == "stage-1" &&
			w.Kind == "dockerfile" &&
			w.Path == "Dockerfile.api" &&
			slices.Contains(w.Ports, "8080") &&
			slices.Contains(w.Ports, "8443/tcp") &&
			slices.Contains(w.DependsOn, "build")
	}) {
		t.Fatalf("expected Dockerfile.api stage-1 workload, got %+v", rf.Workloads)
	}
	if !slices.ContainsFunc(rf.Entrypoints, func(e facts.EntrypointFact) bool {
		return e.Path == "Dockerfile.api" && e.Name == "/usr/local/bin/app --listen=:8080"
	}) {
		t.Fatalf("expected parsed ENTRYPOINT with continuation, got %+v", rf.Entrypoints)
	}
}

func TestComposeScanner_EdgeCasesAndZeroEnvValueLeak(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	writeTestFile(t, filepath.Join(repo, "compose.yaml"), `
services:
  web:
    image: nginx:1.27
    ports:
      - "127.0.0.1:8080:80/tcp"
    environment:
      SUPER_SECRET_ENV: COMPOSE_INLINE_CANARY_MUST_NOT_LEAK
    secrets:
      - source: primary_cert
        target: /etc/ssl/cert.pem
    depends_on:
      - api
  api:
    build: ./api
    ports:
      - target: 9000
        protocol: udp

secrets:
  primary_cert:
    name: prod_tls_cert
    file: ./certs/tls.pem
`)
	writeTestFile(t, filepath.Join(repo, "certs", "tls.pem"), "PEM_CANARY_MUST_NOT_BE_READ\n")

	rf, err := extract.Extract(context.Background(), repo, extract.ExtractOptions{
		Now: "2026-12-28T14:00:00Z",
	})
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}

	raw, err := json.Marshal(rf)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	for _, canary := range []string{"COMPOSE_INLINE_CANARY_MUST_NOT_LEAK", "PEM_CANARY_MUST_NOT_BE_READ"} {
		if strings.Contains(string(raw), canary) {
			t.Fatalf("leaked canary %q into RepoFacts: %s", canary, string(raw))
		}
	}

	if !slices.ContainsFunc(rf.Secrets, func(sec facts.SecretRef) bool {
		return sec.Name == "prod_tls_cert" && sec.Kind == "compose_secret" && slices.Contains(sec.Consumers, "web")
	}) {
		t.Fatalf("expected renamed compose secret prod_tls_cert with web consumer, got %+v", rf.Secrets)
	}
	if !slices.ContainsFunc(rf.Listeners, func(l facts.EndpointFact) bool {
		return l.Component == "web" && l.Port == "8080" && l.Protocol == "tcp"
	}) {
		t.Fatalf("expected web listener on port 8080, got %+v", rf.Listeners)
	}
}

func TestK8sScanner_HelmSkipProjectedVolumesAndList(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	// Unparseable Helm template containing {{ ... }} must be skipped without error.
	writeTestFile(t, filepath.Join(repo, "charts", "app", "templates", "svc.yaml"), `
{{- range .Values.ports }}
- port: {{ . }}
{{- end }}
`)
	// Valid kind: List manifest with projected secret volume, initContainer secretKeyRef, and CronJob.
	writeTestFile(t, filepath.Join(repo, "manifests", "bundle.yaml"), `
apiVersion: v1
kind: List
items:
  - apiVersion: v1
    kind: Secret
    metadata:
      name: init-token
    stringData:
      token: K8S_LIST_CANARY_SECRET
  - apiVersion: apps/v1
    kind: Deployment
    metadata:
      name: worker-deploy
    spec:
      template:
        spec:
          initContainers:
            - name: init
              image: busybox:1.36
              env:
                - name: INIT_TOKEN
                  valueFrom:
                    secretKeyRef:
                      name: init-token
                      key: token
          containers:
            - name: worker
              image: ghcr.io/acme/worker:latest
          volumes:
            - name: bundle
              projected:
                sources:
                  - secret:
                      name: projected-secret
  - apiVersion: networking.k8s.io/v1
    kind: Ingress
    metadata:
      name: fallback-ing
    spec:
      defaultBackend:
        service:
          name: worker-svc
          port:
            number: 8080
`)

	rf, err := extract.Extract(context.Background(), repo, extract.ExtractOptions{
		Now: "2026-12-28T14:00:00Z",
	})
	if err != nil {
		t.Fatalf("Extract failed on Helm + K8s List repo: %v", err)
	}

	raw, err := json.Marshal(rf)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.Contains(string(raw), "K8S_LIST_CANARY_SECRET") {
		t.Fatalf("leaked K8S_LIST_CANARY_SECRET into RepoFacts")
	}

	if !slices.ContainsFunc(rf.Secrets, func(sec facts.SecretRef) bool {
		return sec.Name == "init-token" &&
			slices.Contains(sec.Keys, "token") &&
			slices.Contains(sec.Consumers, "worker-deploy")
	}) {
		t.Fatalf("expected init-token secret with worker-deploy consumer, got %+v", rf.Secrets)
	}
	if !slices.ContainsFunc(rf.Secrets, func(sec facts.SecretRef) bool {
		return sec.Name == "projected-secret" && slices.Contains(sec.Consumers, "worker-deploy")
	}) {
		t.Fatalf("expected projected-secret consumer worker-deploy, got %+v", rf.Secrets)
	}
	if !slices.ContainsFunc(rf.Bindings, func(b facts.BindingFact) bool {
		return b.Kind == "route" && b.Source == "fallback-ing" && b.Target == "worker-svc"
	}) {
		t.Fatalf("expected defaultBackend Ingress route binding, got %+v", rf.Bindings)
	}
}

