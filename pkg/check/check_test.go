package check_test

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/pkg/check"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
	"github.com/amanmagar/drawctl/pkg/render"
)

func TestCheck_CleanUncompressedCompressedAndSVG(t *testing.T) {
	t.Parallel()

	repoDir := createSampleGoRepo(t)
	doc := sampleDiagramIR("abc1234", []string{"infra/main.tf:14", "infra/main.tf:18:2"})

	wb, err := layout.SolveWorkbook(doc, nil, layout.Options{})
	if err != nil {
		t.Fatalf("SolveWorkbook: %v", err)
	}
	opts := render.RenderOptions{Repo: doc.Metadata.Repo, Commit: doc.Metadata.Commit}

	rawDrawio, err := render.WriteDrawio(wb, opts)
	if err != nil {
		t.Fatalf("WriteDrawio: %v", err)
	}
	rawSVG, err := render.WriteDrawioSVG(wb, opts)
	if err != nil {
		t.Fatalf("WriteDrawioSVG: %v", err)
	}
	compressedDrawio := compressDrawioXML(t, rawDrawio)
	compressedSVG := wrapSVGContent(compressedDrawio)

	tmpDir := t.TempDir()
	files := map[string][]byte{
		"clean.drawio":            rawDrawio,
		"clean.drawio.svg":        rawSVG,
		"compressed.drawio":     compressedDrawio,
		"compressed.drawio.svg": compressedSVG,
	}

	ctx := context.Background()
	for name, content := range files {
		p := filepath.Join(tmpDir, name)
		if err := os.WriteFile(p, content, 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", name, err)
		}

		report, err := check.Check(ctx, check.Options{
			DiagramPath: p,
			RepoDir:     repoDir,
			Strict:      true,
		})
		if err != nil {
			t.Fatalf("Check(%s) failed: %v", name, err)
		}
		if len(report.BrokenProvenance) != 0 {
			t.Fatalf("%s: expected 0 broken provenance, got %+v", name, report.BrokenProvenance)
		}
		if len(report.UncoveredComponents) != 0 {
			t.Fatalf("%s: expected 0 uncovered components, got %+v", name, report.UncoveredComponents)
		}
		if !report.Passed(true) || report.ExitCode(true) != 0 {
			t.Fatalf("%s: expected clean pass with exit 0, got exit=%d", name, report.ExitCode(true))
		}
		if report.CheckedProvenances == 0 {
			t.Fatalf("%s: expected CheckedProvenances > 0", name)
		}
	}
}

func TestCheck_LineSuffixTerraformProvenanceDeleted(t *testing.T) {
	t.Parallel()

	repoDir := createSampleGoRepo(t)
	doc := sampleDiagramIR("abc1234", []string{"infra/main.tf:14"})
	diagPath := renderDrawioToTemp(t, doc)

	// Remove infra/main.tf so infra/main.tf:14 becomes broken provenance.
	if err := os.Remove(filepath.Join(repoDir, "infra", "main.tf")); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	report, err := check.Check(context.Background(), check.Options{
		DiagramPath: diagPath,
		RepoDir:     repoDir,
	})
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if len(report.BrokenProvenance) == 0 {
		t.Fatalf("expected broken provenance for deleted infra/main.tf:14, got none")
	}
	var foundState bool
	for _, bp := range report.BrokenProvenance {
		if bp.Provenance != "infra/main.tf:14" {
			t.Fatalf("unexpected broken provenance entry: %+v", bp)
		}
		if bp.CellID == "state" {
			foundState = true
		}
	}
	if !foundState {
		t.Fatalf("expected cell 'state' in broken provenance, got %+v", report.BrokenProvenance)
	}
	if report.ExitCode(false) != 1 {
		t.Fatalf("expected exit code 1, got %d", report.ExitCode(false))
	}
}

func TestCheck_DeletedAndMovedFiles(t *testing.T) {
	t.Parallel()

	t.Run("deleted provenance file fails with exit 1", func(t *testing.T) {
		t.Parallel()
		repoDir := createSampleGoRepo(t)
		doc := sampleDiagramIR("abc1234", []string{"infra/main.tf"})
		diagPath := renderDrawioToTemp(t, doc)

		if err := os.RemoveAll(filepath.Join(repoDir, "internal", "worker")); err != nil {
			t.Fatalf("RemoveAll: %v", err)
		}

		report, err := check.Check(context.Background(), check.Options{
			DiagramPath: diagPath,
			RepoDir:     repoDir,
		})
		if err != nil {
			t.Fatalf("Check failed: %v", err)
		}
		if len(report.BrokenProvenance) == 0 {
			t.Fatalf("expected broken provenance for deleted internal/worker, got none")
		}
		var foundWorker bool
		for _, bp := range report.BrokenProvenance {
			if bp.Provenance != "internal/worker" {
				t.Fatalf("broken provenance = %q, want internal/worker", bp.Provenance)
			}
			if bp.CellID == "worker" {
				foundWorker = true
			}
		}
		if !foundWorker {
			t.Fatalf("expected cell 'worker' in broken provenance, got %+v", report.BrokenProvenance)
		}
		if report.ExitCode(false) != 1 {
			t.Fatalf("exit code = %d, want 1", report.ExitCode(false))
		}
	})

	t.Run("moved entrypoint reports both broken old provenance and uncovered new entrypoint", func(t *testing.T) {
		t.Parallel()
		repoDir := createSampleGoRepo(t)
		doc := sampleDiagramIR("abc1234", []string{"infra/main.tf"})
		diagPath := renderDrawioToTemp(t, doc)

		oldDir := filepath.Join(repoDir, "cmd", "gw")
		newDir := filepath.Join(repoDir, "cmd", "edgegw")
		if err := os.Rename(oldDir, newDir); err != nil {
			t.Fatalf("Rename: %v", err)
		}

		report, err := check.Check(context.Background(), check.Options{
			DiagramPath: diagPath,
			RepoDir:     repoDir,
		})
		if err != nil {
			t.Fatalf("Check failed: %v", err)
		}
		if len(report.BrokenProvenance) == 0 {
			t.Fatalf("expected broken provenance cmd/gw, got none")
		}
		var foundGW bool
		for _, bp := range report.BrokenProvenance {
			if bp.Provenance != "cmd/gw" {
				t.Fatalf("unexpected broken provenance %q, want cmd/gw", bp.Provenance)
			}
			if bp.CellID == "gw" {
				foundGW = true
			}
		}
		if !foundGW {
			t.Fatalf("expected cell 'gw' in broken provenance, got %+v", report.BrokenProvenance)
		}
		if len(report.UncoveredComponents) == 0 {
			t.Fatalf("expected uncovered components for moved cmd/edgegw, got none")
		}
		var foundMoved bool
		for _, uc := range report.UncoveredComponents {
			if uc.Path == "cmd/edgegw/main.go" {
				foundMoved = true
				break
			}
		}
		if !foundMoved {
			t.Fatalf("expected cmd/edgegw/main.go in UncoveredComponents, got %+v", report.UncoveredComponents)
		}
		if report.ExitCode(false) != 1 {
			t.Fatalf("exit code = %d, want 1", report.ExitCode(false))
		}
	})
}

func TestCheck_NewlyAddedComponentDefaultVsStrict(t *testing.T) {
	t.Parallel()

	repoDir := createSampleGoRepo(t)
	doc := sampleDiagramIR("abc1234", []string{"infra/main.tf"})
	diagPath := renderDrawioToTemp(t, doc)

	// Add a brand-new top-level daemon entrypoint and HTTP service not covered by diagram provenance.
	writeFile(t, filepath.Join(repoDir, "cmd", "admin", "main.go"), `package main
import "net/http"
func main() { _ = http.ListenAndServe(":9090", nil) }
`)
	// Also add a test & mock package with main/listener — must remain demoted and NOT trigger drift.
	writeFile(t, filepath.Join(repoDir, "mocks", "fake", "main.go"), `package main
import "net/http"
func main() { _ = http.ListenAndServe(":9999", nil) }
`)

	report, err := check.Check(context.Background(), check.Options{
		DiagramPath: diagPath,
		RepoDir:     repoDir,
		Strict:      false,
	})
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if len(report.BrokenProvenance) != 0 {
		t.Fatalf("expected 0 broken provenance, got %+v", report.BrokenProvenance)
	}
	if len(report.UncoveredComponents) == 0 {
		t.Fatalf("expected uncovered components for cmd/admin/main.go")
	}
	for _, uc := range report.UncoveredComponents {
		if strings.Contains(uc.Path, "mocks/") {
			t.Fatalf("demoted mock component should not be flagged as drift: %+v", uc)
		}
	}

	// Default (non-strict): warning only -> exit 0.
	if !report.Passed(false) || report.ExitCode(false) != 0 {
		t.Fatalf("expected non-strict check to pass with exit 0, got exit=%d", report.ExitCode(false))
	}

	// Strict mode: promoted to failure -> exit 1.
	strictReport, err := check.Check(context.Background(), check.Options{
		DiagramPath: diagPath,
		RepoDir:     repoDir,
		Strict:      true,
	})
	if err != nil {
		t.Fatalf("strict Check failed: %v", err)
	}
	if strictReport.Passed(true) || strictReport.ExitCode(true) != 1 {
		t.Fatalf("expected strict check to fail with exit 1, got exit=%d", strictReport.ExitCode(true))
	}
}

func TestCheck_RejectsNonRepoRelativeProvenanceAndSymlinkEscape(t *testing.T) {
	t.Parallel()

	repoDir := createSampleGoRepo(t)
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	writeFile(t, outsideFile, "outside\n")

	if runtime.GOOS != "windows" {
		if err := os.Symlink(outsideFile, filepath.Join(repoDir, "escape_link.txt")); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
	}

	xmlContent := `<?xml version="1.0" encoding="UTF-8"?>
<mxfile host="drawctl" version="1.0">
  <diagram id="containers_1" name="Containers">
    <mxGraphModel pageWidth="800" pageHeight="600">
      <root>
        <mxCell id="0"/>
        <mxCell id="1" parent="0"/>
        <object id="ext_client" label="External" data-plane="external" data-role="external" data-provenance="[&quot;/nonexistent/external/path&quot;]">
          <mxCell vertex="1" parent="1"><mxGeometry x="20" y="20" width="120" height="60" as="geometry"/></mxCell>
        </object>
        <object id="abs_node" label="Abs" data-plane="data" data-role="service" data-provenance="[&quot;/etc/hosts&quot;]">
          <mxCell vertex="1" parent="1"><mxGeometry x="200" y="20" width="120" height="60" as="geometry"/></mxCell>
        </object>
        <object id="trav_node" label="Trav" data-plane="data" data-role="service" data-provenance="[&quot;../outside.go:10&quot;]">
          <mxCell vertex="1" parent="1"><mxGeometry x="380" y="20" width="120" height="60" as="geometry"/></mxCell>
        </object>
        <object id="badjson_node" label="BadJSON" data-plane="data" data-role="service" data-provenance="[not-json">
          <mxCell vertex="1" parent="1"><mxGeometry x="560" y="20" width="120" height="60" as="geometry"/></mxCell>
        </object>
        <object id="sym_node" label="SymlinkEscape" data-plane="data" data-role="service" data-provenance="[&quot;escape_link.txt&quot;]">
          <mxCell vertex="1" parent="1"><mxGeometry x="200" y="120" width="120" height="60" as="geometry"/></mxCell>
        </object>
        <object id="gw_node" label="GW" data-plane="edge" data-role="gateway" data-provenance="[&quot;cmd/gw&quot;,&quot;internal/worker&quot;]">
          <mxCell vertex="1" parent="1"><mxGeometry x="380" y="120" width="120" height="60" as="geometry"/></mxCell>
        </object>
      </root>
    </mxGraphModel>
  </diagram>
</mxfile>`

	diagPath := filepath.Join(t.TempDir(), "badprov.drawio")
	writeFile(t, diagPath, xmlContent)

	report, err := check.Check(context.Background(), check.Options{
		DiagramPath: diagPath,
		RepoDir:     repoDir,
	})
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}

	brokenCells := map[string]bool{}
	for _, bp := range report.BrokenProvenance {
		brokenCells[bp.CellID] = true
	}
	if brokenCells["ext_client"] {
		t.Fatalf("external node should be skipped, got %+v", report.BrokenProvenance)
	}
	for _, want := range []string{"abs_node", "trav_node", "badjson_node"} {
		if !brokenCells[want] {
			t.Fatalf("expected %s to be flagged as broken provenance, got %+v", want, report.BrokenProvenance)
		}
	}
	if runtime.GOOS != "windows" && !brokenCells["sym_node"] {
		t.Fatalf("expected symlink escape sym_node to be flagged as broken provenance, got %+v", report.BrokenProvenance)
	}
	if report.ExitCode(false) != 1 {
		t.Fatalf("exit code = %d, want 1", report.ExitCode(false))
	}
}

func TestCheck_GitChurnSummary(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not available")
	}

	repoDir := createSampleGoRepo(t)
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repoDir}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}

	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test User")
	runGit("config", "commit.gpgsign", "false")
	runGit("add", ".")
	runGit("commit", "--no-gpg-sign", "-m", "initial")
	commit1 := runGit("rev-parse", "HEAD")

	doc := sampleDiagramIR(commit1, []string{"infra/main.tf"})
	diagPath := renderDrawioToTemp(t, doc)

	// Up to date check.
	repUpToDate, err := check.Check(context.Background(), check.Options{
		DiagramPath: diagPath,
		RepoDir:     repoDir,
	})
	if err != nil {
		t.Fatalf("Check up-to-date failed: %v", err)
	}
	if repUpToDate.GitChurn == nil || !repUpToDate.GitChurn.Available || !repUpToDate.GitChurn.UpToDate || repUpToDate.GitChurn.CommitsBehind != 0 {
		t.Fatalf("unexpected up-to-date GitChurn: %+v", repUpToDate.GitChurn)
	}

	// Make 2 more commits on HEAD.
	writeFile(t, filepath.Join(repoDir, "README.md"), "v2\n")
	runGit("add", "README.md")
	runGit("commit", "--no-gpg-sign", "-m", "docs 1")
	writeFile(t, filepath.Join(repoDir, "README.md"), "v3\n")
	runGit("add", "README.md")
	runGit("commit", "--no-gpg-sign", "-m", "docs 2")
	headSHA := runGit("rev-parse", "HEAD")

	repBehind, err := check.Check(context.Background(), check.Options{
		DiagramPath: diagPath,
		RepoDir:     repoDir,
	})
	if err != nil {
		t.Fatalf("Check behind failed: %v", err)
	}
	if repBehind.GitChurn == nil || !repBehind.GitChurn.Available {
		t.Fatalf("expected GitChurn available, got %+v", repBehind.GitChurn)
	}
	if repBehind.GitChurn.CommitsBehind != 2 || repBehind.GitChurn.UpToDate {
		t.Fatalf("expected 2 commits behind, got %+v", repBehind.GitChurn)
	}
	if repBehind.GitChurn.HeadCommit != headSHA || repBehind.GitChurn.DiagramCommit != commit1 {
		t.Fatalf("unexpected commits in GitChurn: %+v", repBehind.GitChurn)
	}
	if repBehind.ExitCode(true) != 0 {
		t.Fatalf("git churn alone should keep exit code 0, got %d", repBehind.ExitCode(true))
	}
}

func TestCheck_MalformedOrUnreadableInputs(t *testing.T) {
	t.Parallel()

	repoDir := createSampleGoRepo(t)
	tmpDir := t.TempDir()

	malformedCases := map[string]string{
		"empty.drawio":          "   \n",
		"bad_xml.drawio":        "<mxfile><diagram",
		"wrong_root.drawio":     "<html><body>nope</body></html>",
		"missing_svg.drawio.svg": `<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"></svg>`,
		"bad_deflate.drawio":    `<mxfile><diagram id="d1" name="D1">bm90LWRlZmxhdGU=</diagram></mxfile>`,
	}

	ctx := context.Background()
	for name, body := range malformedCases {
		p := filepath.Join(tmpDir, name)
		writeFile(t, p, body)
		_, err := check.Check(ctx, check.Options{DiagramPath: p, RepoDir: repoDir})
		if !errors.Is(err, check.ErrMalformedDiagram) {
			t.Fatalf("%s: expected ErrMalformedDiagram, got %v", name, err)
		}
	}

	_, err := check.Check(ctx, check.Options{
		DiagramPath: filepath.Join(tmpDir, "does-not-exist.drawio"),
		RepoDir:     repoDir,
	})
	if !errors.Is(err, check.ErrMalformedDiagram) {
		t.Fatalf("missing diagram: expected ErrMalformedDiagram, got %v", err)
	}

	validDiag := renderDrawioToTemp(t, sampleDiagramIR("abc", []string{"infra/main.tf"}))
	_, err = check.Check(ctx, check.Options{
		DiagramPath: validDiag,
		RepoDir:     filepath.Join(tmpDir, "missing-repo"),
	})
	if !errors.Is(err, check.ErrInvalidRepo) {
		t.Fatalf("missing repo: expected ErrInvalidRepo, got %v", err)
	}
}

func createSampleGoRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()

	writeFile(t, filepath.Join(repo, "go.mod"), "module github.com/acme/sample\n\ngo 1.23\n")
	writeFile(t, filepath.Join(repo, "cmd", "gw", "main.go"), `package main
import (
	"net/http"
	_ "github.com/acme/sample/internal/worker"
)
func main() {
	_ = http.ListenAndServe(":8080", nil)
}
`)
	writeFile(t, filepath.Join(repo, "internal", "worker", "worker.go"), `package worker
func Run() {
	go func() {}()
}
`)
	writeFile(t, filepath.Join(repo, "infra", "main.tf"), `resource "aws_s3_bucket" "state" {
  bucket = "acme-state"
}
`)
	writeFile(t, filepath.Join(repo, "internal", "worker", "worker_test.go"), `package worker
import "testing"
func TestRun(t *testing.T) {}
`)
	return repo
}

func sampleDiagramIR(commit string, extraProv []string) *ir.DiagramIR {
	dbProv := append([]string{}, extraProv...)
	if len(dbProv) == 0 {
		dbProv = []string{"infra/main.tf"}
	}
	return &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "sample",
			Repo:   "github.com/acme/sample",
			Commit: commit,
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "gw", Label: "Gateway", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gw"}},
					{ID: "worker", Label: "Worker", Role: "worker", Plane: ir.PlaneData, Provenance: []string{"internal/worker"}},
					{ID: "state", Label: "State", Role: "database", Plane: ir.PlaneState, Provenance: dbProv},
				},
				Edges: []ir.Edge{
					{ID: "e1", Source: "client", Target: "gw", Label: "HTTPS", Protocol: "https", Kind: ir.KindData},
					{ID: "e2", Source: "gw", Target: "worker", Label: "Dispatch", Kind: ir.KindAsync},
					{ID: "e3", Source: "worker", Target: "state", Label: "Store", Kind: ir.KindData},
				},
			},
		},
	}
}

func renderDrawioToTemp(t *testing.T, doc *ir.DiagramIR) string {
	t.Helper()
	wb, err := layout.SolveWorkbook(doc, nil, layout.Options{})
	if err != nil {
		t.Fatalf("SolveWorkbook: %v", err)
	}
	data, err := render.WriteDrawio(wb, render.RenderOptions{
		Repo:   doc.Metadata.Repo,
		Commit: doc.Metadata.Commit,
	})
	if err != nil {
		t.Fatalf("WriteDrawio: %v", err)
	}
	outPath := filepath.Join(t.TempDir(), "diagram.drawio")
	writeFile(t, outPath, string(data))
	return outPath
}

func compressDrawioXML(t *testing.T, rawDrawio []byte) []byte {
	t.Helper()
	type rawDiag struct {
		ID    string `xml:"id,attr"`
		Name  string `xml:"name,attr"`
		Inner string `xml:",innerxml"`
	}
	type rawFile struct {
		Host     string    `xml:"host,attr"`
		Diagrams []rawDiag `xml:"diagram"`
	}
	var parsed rawFile
	if err := xml.Unmarshal(rawDrawio, &parsed); err != nil {
		t.Fatalf("xml.Unmarshal: %v", err)
	}

	var out bytes.Buffer
	out.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	fmt.Fprintf(&out, `<mxfile host="%s" version="1.0">`+"\n", parsed.Host)
	for _, d := range parsed.Diagrams {
		escaped := strings.ReplaceAll(url.QueryEscape(strings.TrimSpace(d.Inner)), "+", "%20")
		var comp bytes.Buffer
		fw, err := flate.NewWriter(&comp, flate.DefaultCompression)
		if err != nil {
			t.Fatalf("flate.NewWriter: %v", err)
		}
		if _, err := fw.Write([]byte(escaped)); err != nil {
			t.Fatalf("flate.Write: %v", err)
		}
		if err := fw.Close(); err != nil {
			t.Fatalf("flate.Close: %v", err)
		}
		b64 := base64.StdEncoding.EncodeToString(comp.Bytes())
		fmt.Fprintf(&out, `  <diagram id="%s" name="%s">%s</diagram>`+"\n", d.ID, d.Name, b64)
	}
	out.WriteString("</mxfile>\n")
	return out.Bytes()
}

func wrapSVGContent(mxfile []byte) []byte {
	var escaped bytes.Buffer
	_ = xml.EscapeText(&escaped, bytes.TrimSpace(mxfile))
	return []byte(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100" content="%s"></svg>`,
		escaped.String(),
	))
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
}
