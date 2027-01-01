package extract_test

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"github.com/amanmagar/drawctl/pkg/extract"
	"github.com/amanmagar/drawctl/pkg/facts"
)

func TestProtoScanner_FixtureExtraction(t *testing.T) {
	t.Parallel()

	fixtureDir := filepath.Join("testdata", "protorepo")
	rf, err := extract.Extract(context.Background(), fixtureDir, extract.ExtractOptions{
		Exclude: []string{}, // keep proto/mocks visible to verify demotion
		Now:     "2026-12-28T14:00:00Z",
	})
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}

	if !slices.Contains(rf.Languages, "protobuf") {
		t.Fatalf("expected protobuf in Languages, got %v", rf.Languages)
	}

	// 1. Modules (buf.yaml and option go_package).
	if !slices.ContainsFunc(rf.Modules, func(m facts.ModuleFact) bool {
		return m.Language == "protobuf" && m.Name == "buf.build/acme/gateway" && m.Path == "buf.yaml"
	}) {
		t.Fatalf("expected buf.yaml ModuleFact, got %+v", rf.Modules)
	}
	if !slices.ContainsFunc(rf.Modules, func(m facts.ModuleFact) bool {
		return m.Language == "protobuf" &&
			m.Name == "github.com/acme/protorepo/gen/gateway/v1" &&
			m.Path == "proto/gateway/v1/gateway.proto"
	}) {
		t.Fatalf("expected go_package ModuleFact for gateway.proto, got %+v", rf.Modules)
	}

	// 2. Service & RPC methods (including unary, client-stream, server-stream, bidi-stream).
	wantMethods := []string{
		"GetStatus(StatusRequest) -> StatusResponse",
		"Ping(google.protobuf.Empty) -> google.protobuf.Empty",
		"Tunnel(stream TunnelFrame) -> stream TunnelFrame",
		"UploadChunks(stream UploadChunkRequest) -> UploadSummary",
		"WatchEvents(WatchRequest) -> stream common.v1.Event",
	}
	if !slices.ContainsFunc(rf.Services, func(s facts.ServiceFact) bool {
		return s.Name == "gateway.v1.GatewayService" &&
			s.Kind == "grpc" &&
			s.Protocol == "grpc" &&
			s.Path == "proto/gateway/v1/gateway.proto" &&
			!s.Demoted &&
			slices.Equal(s.Methods, wantMethods)
	}) {
		t.Fatalf("expected GatewayService with streaming methods %v, got %+v", wantMethods, rf.Services)
	}

	// 3. Interface contract.
	if !slices.ContainsFunc(rf.Interfaces, func(i facts.InterfaceFact) bool {
		return i.Name == "GatewayService" &&
			i.Package == "gateway.v1" &&
			i.Path == "proto/gateway/v1/gateway.proto" &&
			slices.Equal(i.Methods, wantMethods) &&
			!i.Demoted
	}) {
		t.Fatalf("expected GatewayService InterfaceFact, got %+v", rf.Interfaces)
	}

	// 4. Packages & message exports (including nested messages).
	var sawCommon, sawGateway, sawMock bool
	for _, p := range rf.Packages {
		switch p.ImportPath {
		case "common.v1":
			sawCommon = true
			if p.Demoted || p.Role != "schema" || p.Path != "proto/common/v1" {
				t.Fatalf("unexpected common.v1 PackageFact: %+v", p)
			}
			for _, msg := range []string{"JobID", "Event", "Event.Metadata"} {
				if !slices.Contains(p.Exports, msg) {
					t.Fatalf("expected message %q in common.v1 exports: %v", msg, p.Exports)
				}
			}
		case "gateway.v1":
			sawGateway = true
			if p.Demoted || p.Role != "rpc" || p.Path != "proto/gateway/v1" {
				t.Fatalf("unexpected gateway.v1 PackageFact: %+v", p)
			}
			for _, exp := range []string{"GatewayService", "StatusRequest", "StatusResponse", "UploadChunkRequest", "UploadSummary", "WatchRequest", "TunnelFrame"} {
				if !slices.Contains(p.Exports, exp) {
					t.Fatalf("expected %q in gateway.v1 exports: %v", exp, p.Exports)
				}
			}
		case "mocks.v1":
			sawMock = true
			if !p.Demoted || p.DemoteReason != "mock" {
				t.Fatalf("expected mocks.v1 demoted with reason mock, got %+v", p)
			}
		}
	}
	if !sawCommon || !sawGateway || !sawMock {
		t.Fatalf("missing proto packages: common=%v gateway=%v mock=%v", sawCommon, sawGateway, sawMock)
	}

	// 5. Internal proto import dependency (skipping well-known google/protobuf/*).
	if !slices.ContainsFunc(rf.Dependencies, func(d facts.DependencyEdge) bool {
		return d.From == "gateway.v1" &&
			d.To == "common.v1" &&
			d.Kind == "proto_import" &&
			d.Path == "proto/gateway/v1/gateway.proto" &&
			!d.Demoted
	}) {
		t.Fatalf("expected proto_import edge gateway.v1 -> common.v1, got %+v", rf.Dependencies)
	}
	if slices.ContainsFunc(rf.Dependencies, func(d facts.DependencyEdge) bool {
		return d.To == "google/protobuf/empty.proto"
	}) {
		t.Fatalf("well-known google/protobuf/empty.proto should not produce internal dependency: %+v", rf.Dependencies)
	}

	// 6. Repo-relative POSIX paths and PruneDemoted.
	for _, f := range rf.Files {
		if _, err := facts.NormalizeRelPath(f); err != nil {
			t.Fatalf("non-repo-relative path %q: %v", f, err)
		}
	}
	pruned := rf.PruneDemoted()
	if len(pruned.Packages) != 2 || len(pruned.Services) != 1 {
		t.Fatalf("unexpected pruned counts: packages=%d services=%d", len(pruned.Packages), len(pruned.Services))
	}
	if pruned.Summary.DemotedMockPackages != 1 {
		t.Fatalf("PruneDemoted must preserve Summary.DemotedMockPackages=1, got %+v", pruned.Summary)
	}
}

func TestProtoScanner_EdgeCasesAndDeterminism(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		files map[string]string
		check func(t *testing.T, rf *facts.RepoFacts)
	}{
		{
			name: "proto2 public/weak imports, custom options, and leading-dot types",
			files: map[string]string{
				"api/base.proto": `
					syntax = "proto2";
					package acme.base;
					message BaseReq { optional string id = 1; }
					message BaseResp { required bool ok = 1; }
				`,
				"api/admin.proto": `
					edition = "2023";
					package acme.admin;
					import public "api/base.proto";
					option (custom.pkg.meta) = { tag: "internal" };
					service AdminAPI {
						rpc Check (.acme.base.BaseReq) returns (.acme.base.BaseResp) {
							option (google.api.http) = { get: "/v1/check" };
						}
					}
				`,
			},
			check: func(t *testing.T, rf *facts.RepoFacts) {
				t.Helper()
				if !slices.ContainsFunc(rf.Services, func(s facts.ServiceFact) bool {
					return s.Name == "acme.admin.AdminAPI" &&
						slices.Contains(s.Methods, "Check(acme.base.BaseReq) -> acme.base.BaseResp")
				}) {
					t.Fatalf("expected AdminAPI Check method, got %+v", rf.Services)
				}
				if !slices.ContainsFunc(rf.Dependencies, func(d facts.DependencyEdge) bool {
					return d.From == "acme.admin" && d.To == "acme.base" && d.Kind == "proto_import"
				}) {
					t.Fatalf("expected proto_import edge acme.admin -> acme.base, got %+v", rf.Dependencies)
				}
			},
		},
		{
			name: "test directory proto demoted",
			files: map[string]string{
				"test/fixture.proto": `
					syntax = "proto3";
					package test.v1;
					service FixtureSvc {
						rpc Ping (PingReq) returns (PingResp);
					}
					message PingReq {}
					message PingResp {}
				`,
			},
			check: func(t *testing.T, rf *facts.RepoFacts) {
				t.Helper()
				if !slices.ContainsFunc(rf.Packages, func(p facts.PackageFact) bool {
					return p.ImportPath == "test.v1" && p.Demoted && p.DemoteReason == "test"
				}) {
					t.Fatalf("expected test.v1 demoted as test, got %+v", rf.Packages)
				}
				if !slices.ContainsFunc(rf.Services, func(s facts.ServiceFact) bool {
					return s.Name == "test.v1.FixtureSvc" && s.Demoted
				}) {
					t.Fatalf("expected FixtureSvc marked Demoted=true, got %+v", rf.Services)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := t.TempDir()
			for rel, content := range tt.files {
				writeTestFile(t, filepath.Join(repo, filepath.FromSlash(rel)), content)
			}
			opts := extract.ExtractOptions{Now: "2026-12-28T14:00:00Z"}
			rf1, err := extract.Extract(context.Background(), repo, opts)
			if err != nil {
				t.Fatalf("first Extract failed: %v", err)
			}
			rf2, err := extract.Extract(context.Background(), repo, opts)
			if err != nil {
				t.Fatalf("second Extract failed: %v", err)
			}
			b1, _ := json.Marshal(rf1)
			b2, _ := json.Marshal(rf2)
			if !bytes.Equal(b1, b2) {
				t.Fatalf("non-deterministic output:\n%s\nvs\n%s", string(b1), string(b2))
			}
			tt.check(t, rf1)
		})
	}
}
