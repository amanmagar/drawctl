package render

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/amanmagar/drawctl/pkg/facts"
	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/icons"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
)

// EmitterFunc serializes a SolvedWorkbook into an output artifact format (e.g. .drawio, .drawio.svg).
type EmitterFunc func(wb *geometry.SolvedWorkbook, opts RenderOptions) ([]byte, error)

// DecodedEmitterFunc serializes a reconciled DecodedWorkbook into an output artifact format.
type DecodedEmitterFunc func(dw *DecodedWorkbook) ([]byte, error)

var (
	emitterMu       sync.RWMutex
	emitters        = map[string]EmitterFunc{}
	decodedEmitters = map[string]DecodedEmitterFunc{}
)

func init() {
	RegisterEmitter(".drawio", WriteDrawio)
	RegisterDecodedEmitter(".drawio", WriteDrawioFromDecoded)
}

// RegisterEmitter registers an EmitterFunc for a file suffix (e.g. ".drawio", ".drawio.svg").
func RegisterEmitter(suffix string, fn EmitterFunc) {
	emitterMu.Lock()
	defer emitterMu.Unlock()
	emitters[suffix] = fn
}

// RegisterDecodedEmitter registers a DecodedEmitterFunc for a file suffix.
func RegisterDecodedEmitter(suffix string, fn DecodedEmitterFunc) {
	emitterMu.Lock()
	defer emitterMu.Unlock()
	decodedEmitters[suffix] = fn
}

// NormalizeOutputPrefix strips trailing ".drawio.svg" or ".drawio" suffixes so callers
// can pass either a bare prefix or a filename.
func NormalizeOutputPrefix(prefix string) string {
	trimmed := strings.TrimSpace(prefix)
	if trimmed == "" {
		return "architecture"
	}
	lower := strings.ToLower(trimmed)
	if strings.HasSuffix(lower, ".drawio.svg") {
		return trimmed[:len(trimmed)-len(".drawio.svg")]
	}
	if strings.HasSuffix(lower, ".drawio") {
		return trimmed[:len(trimmed)-len(".drawio")]
	}
	return trimmed
}

// RenderToPrefix writes all registered output artifacts for wb at <prefix><suffix>.
func RenderToPrefix(wb *geometry.SolvedWorkbook, prefix string, opts RenderOptions) ([]string, error) {
	if wb == nil {
		return nil, fmt.Errorf("solved workbook is nil")
	}
	normPrefix := NormalizeOutputPrefix(prefix)
	if dir := filepath.Dir(normPrefix); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create output directory %q: %w", dir, err)
		}
	}

	emitterMu.RLock()
	suffixes := make([]string, 0, len(emitters))
	snapshot := make(map[string]EmitterFunc, len(emitters))
	for s, fn := range emitters {
		suffixes = append(suffixes, s)
		snapshot[s] = fn
	}
	emitterMu.RUnlock()
	slices.Sort(suffixes)

	written := make([]string, 0, len(suffixes))
	for _, s := range suffixes {
		data, err := snapshot[s](wb, opts)
		if err != nil {
			return nil, fmt.Errorf("emit %s: %w", s, err)
		}
		outPath := normPrefix + s
		if err := os.WriteFile(outPath, data, 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", outPath, err)
		}
		written = append(written, outPath)
	}
	return written, nil
}

// RenderDecodedToPrefix writes all registered decoded output artifacts for dw at <prefix><suffix>.
func RenderDecodedToPrefix(dw *DecodedWorkbook, prefix string) ([]string, error) {
	if dw == nil {
		return nil, fmt.Errorf("decoded workbook is nil")
	}
	normPrefix := NormalizeOutputPrefix(prefix)
	if dir := filepath.Dir(normPrefix); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create output directory %q: %w", dir, err)
		}
	}

	emitterMu.RLock()
	suffixes := make([]string, 0, len(decodedEmitters))
	snapshot := make(map[string]DecodedEmitterFunc, len(decodedEmitters))
	for s, fn := range decodedEmitters {
		suffixes = append(suffixes, s)
		snapshot[s] = fn
	}
	emitterMu.RUnlock()
	slices.Sort(suffixes)

	written := make([]string, 0, len(suffixes))
	for _, s := range suffixes {
		data, err := snapshot[s](dw)
		if err != nil {
			return nil, fmt.Errorf("emit decoded %s: %w", s, err)
		}
		outPath := normPrefix + s
		if err := os.WriteFile(outPath, data, 0o644); err != nil {
			return nil, fmt.Errorf("write %s: %w", outPath, err)
		}
		written = append(written, outPath)
	}
	return written, nil
}

// WriteDrawio serializes wb into clean, uncompressed multi-tab <mxfile> Draw.io XML.
func WriteDrawio(wb *geometry.SolvedWorkbook, opts RenderOptions) ([]byte, error) {
	dw, err := solvedToDecoded(wb, opts)
	if err != nil {
		return nil, err
	}
	return WriteDrawioFromDecoded(dw)
}

// WriteDrawioFromDecoded serializes dw into clean, uncompressed <mxfile> Draw.io XML.
func WriteDrawioFromDecoded(dw *DecodedWorkbook) ([]byte, error) {
	if dw == nil {
		return nil, fmt.Errorf("decoded workbook is nil")
	}

	host := dw.Host
	if host == "" {
		host = "drawctl"
	}

	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	fmt.Fprintf(&buf, `<mxfile host="%s" version="1.0">`+"\n", xmlEscape(host))

	for i, diag := range dw.Diagrams {
		diagID := diag.ID
		if diagID == "" {
			diagID = fmt.Sprintf("tab_%d", i+1)
		}
		diagName := diag.Name
		if diagName == "" {
			diagName = diagID
		}
		pageW := diag.Width
		if pageW <= 0 {
			pageW = 1200
		}
		pageH := diag.Height
		if pageH <= 0 {
			pageH = 800
		}

		fmt.Fprintf(&buf, `  <diagram id="%s" name="%s">`+"\n", xmlEscape(diagID), xmlEscape(diagName))
		fmt.Fprintf(&buf,
			`    <mxGraphModel dx="1422" dy="762" grid="1" gridSize="10" guides="1" tooltips="1" connect="1" arrows="1" fold="1" page="1" pageScale="1" pageWidth="%d" pageHeight="%d" math="0" shadow="0">`+"\n",
			pageW, pageH,
		)
		buf.WriteString("      <root>\n")

		hasRoot0 := false
		hasRoot1 := false
		for _, c := range diag.Cells {
			if c.ID == "0" {
				hasRoot0 = true
			}
			if c.ID == "1" {
				hasRoot1 = true
			}
		}
		if !hasRoot0 {
			buf.WriteString(`        <mxCell id="0"/>` + "\n")
		}
		if !hasRoot1 {
			buf.WriteString(`        <mxCell id="1" parent="0"/>` + "\n")
		}

		for _, cell := range diag.Cells {
			writeDecodedCell(&buf, cell)
		}

		buf.WriteString("      </root>\n")
		buf.WriteString("    </mxGraphModel>\n")
		buf.WriteString("  </diagram>\n")
	}

	buf.WriteString("</mxfile>\n")
	return buf.Bytes(), nil
}

func writeDecodedCell(buf *bytes.Buffer, cell DecodedCell) {
	if cell.ID == "0" {
		buf.WriteString(`        <mxCell id="0"/>` + "\n")
		return
	}
	if cell.ID == "1" {
		parent := cell.Parent
		if parent == "" {
			parent = "0"
		}
		fmt.Fprintf(buf, `        <mxCell id="1" parent="%s"/>`+"\n", xmlEscape(parent))
		return
	}

	useObject := len(cell.DataAttrs) > 0
	if useObject {
		fmt.Fprintf(buf, `        <object id="%s" label="%s"`, xmlEscape(cell.ID), xmlEscape(cell.Value))
		attrKeys := make([]string, 0, len(cell.DataAttrs))
		for k := range cell.DataAttrs {
			attrKeys = append(attrKeys, k)
		}
		sort.Strings(attrKeys)
		for _, k := range attrKeys {
			fmt.Fprintf(buf, ` %s="%s"`, xmlEscape(k), xmlEscape(cell.DataAttrs[k]))
		}
		buf.WriteString(">\n")
		buf.WriteString("          <mxCell")
	} else {
		fmt.Fprintf(buf, `        <mxCell id="%s"`, xmlEscape(cell.ID))
		if cell.Value != "" {
			fmt.Fprintf(buf, ` value="%s"`, xmlEscape(cell.Value))
		}
	}

	if cell.Style != "" {
		fmt.Fprintf(buf, ` style="%s"`, xmlEscape(cell.Style))
	}
	if cell.Vertex {
		buf.WriteString(` vertex="1"`)
	}
	if cell.Edge {
		buf.WriteString(` edge="1"`)
	}
	parent := cell.Parent
	if parent == "" {
		parent = "1"
	}
	fmt.Fprintf(buf, ` parent="%s"`, xmlEscape(parent))
	if cell.Source != "" {
		fmt.Fprintf(buf, ` source="%s"`, xmlEscape(cell.Source))
	}
	if cell.Target != "" {
		fmt.Fprintf(buf, ` target="%s"`, xmlEscape(cell.Target))
	}

	hasOffset := cell.Geometry != nil && cell.Geometry.Offset != nil && (cell.Geometry.Offset.X != 0 || cell.Geometry.Offset.Y != 0)
	hasGeom := cell.Geometry != nil || len(cell.Points) > 0 || hasOffset
	if !hasGeom {
		buf.WriteString("/>\n")
		if useObject {
			buf.WriteString("        </object>\n")
		}
		return
	}

	buf.WriteString(">\n")
	indent := "          "
	if useObject {
		indent = "            "
	}
	writeCellGeometry(buf, indent, cell.Geometry, cell.Points)

	if useObject {
		buf.WriteString("          </mxCell>\n")
		buf.WriteString("        </object>\n")
	} else {
		buf.WriteString("        </mxCell>\n")
	}
}

func writeCellGeometry(buf *bytes.Buffer, indent string, g *DecodedGeometry, pts []geometry.Point) {
	buf.WriteString(indent)
	buf.WriteString("<mxGeometry")
	if g != nil {
		if g.Relative {
			if g.X != 0 {
				fmt.Fprintf(buf, ` x="%s"`, formatFloat(g.X))
			}
			if g.Y != 0 {
				fmt.Fprintf(buf, ` y="%s"`, formatFloat(g.Y))
			}
			buf.WriteString(` relative="1"`)
		} else {
			fmt.Fprintf(buf, ` x="%s" y="%s"`, formatFloat(g.X), formatFloat(g.Y))
		}
		if g.Width > 0 {
			fmt.Fprintf(buf, ` width="%s"`, formatFloat(g.Width))
		}
		if g.Height > 0 {
			fmt.Fprintf(buf, ` height="%s"`, formatFloat(g.Height))
		}
	} else if len(pts) > 0 {
		buf.WriteString(` relative="1"`)
	}
	buf.WriteString(` as="geometry"`)

	hasOffset := g != nil && g.Offset != nil && (g.Offset.X != 0 || g.Offset.Y != 0)
	if len(pts) == 0 && !hasOffset {
		buf.WriteString("/>\n")
		return
	}

	buf.WriteString(">\n")
	if len(pts) > 0 {
		fmt.Fprintf(buf, "%s  <Array as=\"points\">\n", indent)
		for _, p := range pts {
			fmt.Fprintf(buf, "%s    <mxPoint x=\"%d\" y=\"%d\"/>\n", indent, p.X, p.Y)
		}
		fmt.Fprintf(buf, "%s  </Array>\n", indent)
	}
	if hasOffset {
		fmt.Fprintf(buf, "%s  <mxPoint x=\"%d\" y=\"%d\" as=\"offset\"/>\n", indent, g.Offset.X, g.Offset.Y)
	}
	fmt.Fprintf(buf, "%s</mxGeometry>\n", indent)
}

func solvedToDecoded(wb *geometry.SolvedWorkbook, opts RenderOptions) (*DecodedWorkbook, error) {
	commit := opts.Commit
	if commit == "" {
		commit = wb.Metadata.Commit
	}
	repo := opts.Repo
	if repo == "" {
		repo = wb.Metadata.Repo
	}

	dw := &DecodedWorkbook{
		Host:     "drawctl",
		Metadata: wb.Metadata,
		Diagrams: make([]DecodedDiagram, 0, len(wb.Views)),
	}

	for i, sv := range wb.Views {
		diagID := fmt.Sprintf("%s_%d", sv.Type, i+1)
		if sv.Type == "" {
			diagID = fmt.Sprintf("view_%d", i+1)
		}
		diagName := sv.Title
		if diagName == "" {
			diagName = sv.Type
		}

		diag := DecodedDiagram{
			ID:     diagID,
			Name:   diagName,
			Width:  sv.Width,
			Height: sv.Height,
			Cells:  []DecodedCell{},
		}

		containerRects := make(map[string]geometry.Rect, len(sv.Containers))
		for _, c := range sv.Containers {
			containerRects[c.ID] = c.Rect
		}

		// Render phase bands (background) for sequence views.
		for idx, pb := range sv.PhaseBands {
			diag.Cells = append(diag.Cells, DecodedCell{
				ID:     fmt.Sprintf("phase_%d", idx+1),
				Value:  pb.Label,
				Style:  "rounded=0;whiteSpace=wrap;html=1;fillColor=#f8f9fa;strokeColor=#dee2e6;dashed=1;verticalAlign=top;align=left;spacingLeft=8;fontSize=11;fontStyle=1;",
				Parent: "1",
				Vertex: true,
				Geometry: &DecodedGeometry{
					X:      float64(pb.Rect.X),
					Y:      float64(pb.Rect.Y),
					Width:  float64(pb.Rect.W),
					Height: float64(pb.Rect.H),
				},
			})
		}

		// Render containers in order.
		for _, c := range sv.Containers {
			parent := "1"
			gx, gy := c.Rect.X, c.Rect.Y
			if c.Parent != "" {
				if pr, ok := containerRects[c.Parent]; ok {
					parent = c.Parent
					gx = c.Rect.X - pr.X
					gy = c.Rect.Y - pr.Y
				}
			}

			provJSON, err := encodeProvenance(c.Provenance)
			if err != nil {
				return nil, fmt.Errorf("container %q provenance: %w", c.ID, err)
			}

			spec, hasIcon := icons.Resolve(c.Icon, c.Role, c.NetworkZone, c.Label, c.Sublabel, c.Metadata, true)
			useGroupIcon := hasIcon && spec.DrawioGroupStyle != ""

			displayLabel := formatLabel(c.Label, c.Sublabel)
			style := containerStyle(c.Role, c.Plane)
			if useGroupIcon {
				displayLabel = formatGroupHeader(c.Label, c.Sublabel)
				style = spec.DrawioGroupStyle
			}
			attrs := map[string]string{
				"data-model-id":     c.ID,
				"data-plane":        c.Plane,
				"data-role":         c.Role,
				"data-source-label": displayLabel,
			}
			if useGroupIcon {
				attrs["data-icon"] = spec.ID
			}
			if provJSON != "" {
				attrs["data-provenance"] = provJSON
			}
			if commit != "" {
				attrs["data-commit"] = commit
			}
			if repo != "" {
				attrs["data-repo"] = repo
			}
			if c.NetworkZone != "" {
				attrs["data-network-zone"] = c.NetworkZone
			}

			diag.Cells = append(diag.Cells, DecodedCell{
				ID:     c.ID,
				Value:  displayLabel,
				Style:  style,
				Parent: parent,
				Vertex: true,
				Geometry: &DecodedGeometry{
					X:      float64(gx),
					Y:      float64(gy),
					Width:  float64(c.Rect.W),
					Height: float64(c.Rect.H),
				},
				DataAttrs: attrs,
			})
		}

		// Render positioned leaf nodes.
		for _, n := range sv.Nodes {
			parent := "1"
			gx, gy := n.Rect.X, n.Rect.Y
			if n.Parent != "" {
				if pr, ok := containerRects[n.Parent]; ok {
					parent = n.Parent
					gx = n.Rect.X - pr.X
					gy = n.Rect.Y - pr.Y
				}
			}

			provJSON, err := encodeProvenance(n.Provenance)
			if err != nil {
				return nil, fmt.Errorf("node %q provenance: %w", n.ID, err)
			}

			spec, hasIcon := icons.Resolve(n.Icon, n.Role, n.NetworkZone, n.Label, n.Sublabel, n.Metadata, false)
			displayLabel := FormatVertexValue(n.Label, n.Sublabel, hasIcon)
			style := nodeStyle(n.Role, n.Plane)
			if hasIcon {
				style = spec.DrawioLeafStyle
			}
			attrs := map[string]string{
				"data-model-id":     n.ID,
				"data-plane":        n.Plane,
				"data-role":         n.Role,
				"data-source-label": displayLabel,
			}
			if hasIcon {
				attrs["data-icon"] = spec.ID
			}
			if provJSON != "" {
				attrs["data-provenance"] = provJSON
			}
			if commit != "" {
				attrs["data-commit"] = commit
			}
			if repo != "" {
				attrs["data-repo"] = repo
			}
			if n.NetworkZone != "" {
				attrs["data-network-zone"] = n.NetworkZone
			}

			diag.Cells = append(diag.Cells, DecodedCell{
				ID:     n.ID,
				Value:  displayLabel,
				Style:  style,
				Parent: parent,
				Vertex: true,
				Geometry: &DecodedGeometry{
					X:      float64(gx),
					Y:      float64(gy),
					Width:  float64(n.Rect.W),
					Height: float64(n.Rect.H),
				},
				DataAttrs: attrs,
			})
		}

		// Render sequence lifelines & activations when present.
		for _, ll := range sv.Lifelines {
			provJSON, err := encodeProvenance(ll.Provenance)
			if err != nil {
				return nil, fmt.Errorf("lifeline %q provenance: %w", ll.NodeID, err)
			}
			displayLabel := formatLabel(ll.Label, ll.Sublabel)
			attrs := map[string]string{
				"data-model-id":     ll.NodeID,
				"data-plane":        ll.Plane,
				"data-role":         ll.Role,
				"data-source-label": displayLabel,
			}
			if provJSON != "" {
				attrs["data-provenance"] = provJSON
			}
			if commit != "" {
				attrs["data-commit"] = commit
			}
			if repo != "" {
				attrs["data-repo"] = repo
			}
			diag.Cells = append(diag.Cells, DecodedCell{
				ID:     ll.NodeID,
				Value:  displayLabel,
				Style:  "shape=umlLifeline;perimeter=lifelinePerimeter;whiteSpace=wrap;html=1;container=1;collapsible=0;recursiveResize=0;outlineConnect=0;fillColor=" + layout.ColorForRole(ll.Role, ll.Plane) + ";strokeColor=" + strokeColorForPlane(ll.Plane) + ";",
				Parent: "1",
				Vertex: true,
				Geometry: &DecodedGeometry{
					X:      float64(ll.HeaderRect.X),
					Y:      float64(ll.HeaderRect.Y),
					Width:  float64(ll.HeaderRect.W),
					Height: float64(ll.BottomY - ll.HeaderRect.Y),
				},
				DataAttrs: attrs,
			})
		}
		for idx, ab := range sv.Activations {
			diag.Cells = append(diag.Cells, DecodedCell{
				ID:     fmt.Sprintf("%s_act_%d", ab.NodeID, idx+1),
				Style:  "rounded=0;whiteSpace=wrap;html=1;fillColor=#dae8fc;strokeColor=#6c8ebf;",
				Parent: "1",
				Vertex: true,
				Geometry: &DecodedGeometry{
					X:      float64(ab.Rect.X),
					Y:      float64(ab.Rect.Y),
					Width:  float64(ab.Rect.W),
					Height: float64(ab.Rect.H),
				},
			})
		}

		// Render edges.
		nodeRectMap := make(map[string]geometry.Rect, len(sv.Nodes)+len(sv.Containers)+len(sv.Lifelines))
		lifelineIDs := make(map[string]bool, len(sv.Lifelines))
		for _, c := range sv.Containers {
			nodeRectMap[c.ID] = c.Rect
		}
		for _, n := range sv.Nodes {
			nodeRectMap[n.ID] = n.Rect
		}
		for _, ll := range sv.Lifelines {
			nodeRectMap[ll.NodeID] = ll.HeaderRect
			lifelineIDs[ll.NodeID] = true
		}

		for _, e := range sv.Edges {
			displayLabel := formatEdgeLabel(e.Label, e.Protocol)
			attrs := map[string]string{
				"data-model-id":     e.ID,
				"data-kind":         e.Kind,
				"data-source-label": displayLabel,
			}
			if e.Protocol != "" {
				attrs["data-protocol"] = e.Protocol
			}
			if commit != "" {
				attrs["data-commit"] = commit
			}

			geom := &DecodedGeometry{
				Relative: true,
			}
			if displayLabel != "" && e.LabelPos != nil {
				poly := buildSolvedEdgePolyline(e, nodeRectMap, lifelineIDs)
				if len(poly) >= 2 {
					relX, off := encodeEdgeLabelGeometry(poly, *e.LabelPos)
					geom.X = relX
					geom.Offset = off
				}
			}

			diag.Cells = append(diag.Cells, DecodedCell{
				ID:        e.ID,
				Value:     displayLabel,
				Style:     edgeStyle(e),
				Parent:    "1",
				Source:    e.Source,
				Target:    e.Target,
				Edge:      true,
				Geometry:  geom,
				Points:    slices.Clone(e.Waypoints),
				DataAttrs: attrs,
			})
		}

		// Render auto-generated Legend when 3+ distinct roles appear.
		legendItems := sv.Legend
		legendRect := sv.LegendRect
		if len(legendItems) >= 3 && legendRect != nil {
			diag.Cells = append(diag.Cells, DecodedCell{
				ID:     "legend_box",
				Value:  "Legend",
				Style:  "swimlane;fontStyle=1;startSize=24;fillColor=#ffffff;strokeColor=#999999;rounded=1;arcSize=8;",
				Parent: "1",
				Vertex: true,
				Geometry: &DecodedGeometry{
					X:      float64(legendRect.X),
					Y:      float64(legendRect.Y),
					Width:  float64(legendRect.W),
					Height: float64(legendRect.H),
				},
			})
			cols := min(len(legendItems), 4)
			for idx, item := range legendItems {
				col := idx % cols
				row := idx / cols
				ix := 10 + col*140
				iy := 30 + row*30
				diag.Cells = append(diag.Cells, DecodedCell{
					ID:     fmt.Sprintf("legend_item_%s", item.Role),
					Value:  item.Label,
					Style:  fmt.Sprintf("rounded=1;whiteSpace=wrap;html=1;fillColor=%s;strokeColor=#666666;fontColor=%s;fontSize=11;", item.Color, contrastTextColor(item.Color)),
					Parent: "legend_box",
					Vertex: true,
					Geometry: &DecodedGeometry{
						X:      float64(ix),
						Y:      float64(iy),
						Width:  120,
						Height: 20,
					},
				})
			}
		}

		dw.Diagrams = append(dw.Diagrams, diag)
	}

	return dw, nil
}

func encodeProvenance(prov []string) (string, error) {
	if len(prov) == 0 {
		return "", nil
	}
	clean := make([]string, 0, len(prov))
	for _, p := range prov {
		trimmed := facts.StripLineSuffix(p)
		norm, err := facts.NormalizeRelPath(trimmed)
		if err != nil {
			return "", err
		}
		// Preserve optional :line suffix on normalized repo-relative path.
		if trimmed != strings.TrimSpace(p) {
			suffix := strings.TrimSpace(p)[len(trimmed):]
			clean = append(clean, norm+suffix)
		} else {
			clean = append(clean, norm)
		}
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func formatLabel(label, sublabel string) string {
	if strings.TrimSpace(sublabel) == "" {
		return label
	}
	return label + "\n" + sublabel
}

// FormatGroupHeader formats a single-line header label for corner-badged cloud groups.
func FormatGroupHeader(label, sublabel string) string {
	return formatGroupHeader(label, sublabel)
}

func formatGroupHeader(label, sublabel string) string {
	l := strings.TrimSpace(label)
	s := strings.TrimSpace(sublabel)
	if s == "" {
		return l
	}
	return l + " — " + s
}

// FormatVertexValue formats a vertex label for Draw.io XML and syncer comparison.
// Pure-icon leaf nodes omit whiteSpace=wrap and use HTML <br> tags so wide 2-line labels
// stay centered below the 60x60 icon tile.
func FormatVertexValue(label, sublabel string, hasLeafIcon bool) string {
	if !hasLeafIcon {
		return formatLabel(label, sublabel)
	}
	l := strings.TrimSpace(label)
	s := strings.TrimSpace(sublabel)
	if s == "" {
		return "<b>" + xmlEscape(l) + "</b>"
	}
	return "<b>" + xmlEscape(l) + `</b><br><font color="#545B64" style="font-size:10px">` + xmlEscape(s) + "</font>"
}

func formatEdgeLabel(label, protocol string) string {
	l := strings.TrimSpace(label)
	p := strings.TrimSpace(protocol)
	if p == "" {
		return l
	}
	if l == "" {
		return p
	}
	if strings.Contains(strings.ToLower(l), strings.ToLower(p)) {
		return l
	}
	return fmt.Sprintf("%s (%s)", l, p)
}

func containerStyle(role, plane string) string {
	fill := layout.ColorForRole(role, plane)
	stroke := strokeColorForPlane(plane)
	dashed := ""
	if plane == ir.PlaneExternal || role == "zone" || role == "vpc" || role == "subnet" {
		dashed = "dashed=1;"
	}
	return fmt.Sprintf(
		"swimlane;whiteSpace=wrap;html=1;startSize=30;rounded=1;arcSize=8;pointerEvents=0;fillColor=%s;strokeColor=%s;fontStyle=1;%s",
		fill, stroke, dashed,
	)
}

func nodeStyle(role, plane string) string {
	fill := layout.ColorForRole(role, plane)
	stroke := strokeColorForPlane(plane)
	shape := "rounded=1;arcSize=10;"
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "database", "store":
		shape = "shape=cylinder3;whiteSpace=wrap;boundedLbl=1;backgroundOutline=1;size=12;"
	case "external", "client":
		shape = "rounded=1;arcSize=16;dashed=1;"
	}
	return fmt.Sprintf(
		"%swhiteSpace=wrap;html=1;fillColor=%s;strokeColor=%s;fontSize=12;",
		shape, fill, stroke,
	)
}

func edgeStyle(e geometry.RoutedEdge) string {
	stroke := "#333333"
	switch e.Kind {
	case ir.KindControl, ir.KindConfig:
		stroke = "#9673a6"
	case ir.KindObserve:
		stroke = "#d6b656"
	case ir.KindData, ir.KindSync:
		stroke = "#6c8ebf"
	case ir.KindAsync:
		stroke = "#82b366"
	}
	dashed := "0"
	if e.Dashed {
		dashed = "1"
	}
	arrow := "endArrow=block;endFill=1;endSize=6;"
	if e.Kind == ir.KindReturn {
		arrow = "endArrow=open;endFill=0;endSize=7;"
	}
	return fmt.Sprintf(
		"edgeStyle=orthogonalEdgeStyle;rounded=1;orthogonalLoop=1;jettySize=auto;html=1;dashed=%s;strokeColor=%s;strokeWidth=1.5;%sfontSize=11;fontColor=#1f2328;labelBackgroundColor=#ffffff;exitX=%s;exitY=%s;exitDx=0;exitDy=0;entryX=%s;entryY=%s;entryDx=0;entryDy=0;",
		dashed,
		stroke,
		arrow,
		formatFloat(e.ExitX),
		formatFloat(e.ExitY),
		formatFloat(e.EntryX),
		formatFloat(e.EntryY),
	)
}

func encodeEdgeLabelGeometry(poly []geometry.Point, target geometry.Point) (float64, *geometry.Point) {
	if len(poly) < 2 {
		return 0, nil
	}
	totalLen := 0.0
	for i := 0; i < len(poly)-1; i++ {
		dx := float64(poly[i+1].X - poly[i].X)
		dy := float64(poly[i+1].Y - poly[i].Y)
		totalLen += math.Hypot(dx, dy)
	}
	if totalLen <= 0.001 {
		return 0, nil
	}

	bestDistSq := math.MaxFloat64
	bestArc := totalLen / 2.0
	bestProjX := float64(poly[0].X)
	bestProjY := float64(poly[0].Y)
	cum := 0.0
	for i := 0; i < len(poly)-1; i++ {
		x1, y1 := float64(poly[i].X), float64(poly[i].Y)
		x2, y2 := float64(poly[i+1].X), float64(poly[i+1].Y)
		dx, dy := x2-x1, y2-y1
		segLenSq := dx*dx + dy*dy
		segLen := math.Sqrt(segLenSq)
		t := 0.0
		if segLenSq > 0 {
			t = ((float64(target.X)-x1)*dx + (float64(target.Y)-y1)*dy) / segLenSq
			if t < 0 {
				t = 0
			} else if t > 1 {
				t = 1
			}
		}
		px, py := x1+t*dx, y1+t*dy
		dSq := (float64(target.X)-px)*(float64(target.X)-px) + (float64(target.Y)-py)*(float64(target.Y)-py)
		if dSq < bestDistSq {
			bestDistSq = dSq
			bestArc = cum + t*segLen
			bestProjX = px
			bestProjY = py
		}
		cum += segLen
	}

	relX := math.Round(((2.0*bestArc/totalLen)-1.0)*1000) / 1000
	offX := target.X - int(math.Round(bestProjX))
	offY := target.Y - int(math.Round(bestProjY))
	if offX != 0 || offY != 0 {
		return relX, &geometry.Point{X: offX, Y: offY}
	}
	return relX, nil
}

func decodeEdgeLabelPos(poly []geometry.Point, g *DecodedGeometry) *geometry.Point {
	if g == nil || !g.Relative || (g.X == 0 && g.Offset == nil) || len(poly) < 2 {
		return nil
	}
	totalLen := 0.0
	for i := 0; i < len(poly)-1; i++ {
		totalLen += math.Hypot(float64(poly[i+1].X-poly[i].X), float64(poly[i+1].Y-poly[i].Y))
	}
	if totalLen <= 0.001 {
		return nil
	}
	frac := (g.X + 1.0) / 2.0
	if frac < 0 {
		frac = 0
	} else if frac > 1 {
		frac = 1
	}
	targetArc := frac * totalLen
	cum := 0.0
	px, py := float64(poly[len(poly)-1].X), float64(poly[len(poly)-1].Y)
	for i := 0; i < len(poly)-1; i++ {
		x1, y1 := float64(poly[i].X), float64(poly[i].Y)
		x2, y2 := float64(poly[i+1].X), float64(poly[i+1].Y)
		segLen := math.Hypot(x2-x1, y2-y1)
		if cum+segLen >= targetArc && segLen > 0 {
			t := (targetArc - cum) / segLen
			px = x1 + t*(x2-x1)
			py = y1 + t*(y2-y1)
			break
		}
		cum += segLen
	}
	if g.Offset != nil {
		px += float64(g.Offset.X)
		py += float64(g.Offset.Y)
	}
	pt := geometry.Point{X: int(math.Round(px)), Y: int(math.Round(py))}
	return &pt
}

func strokeColorForPlane(plane string) string {
	switch plane {
	case ir.PlaneExternal:
		return "#666666"
	case ir.PlaneEdge:
		return "#6c8ebf"
	case ir.PlaneControl:
		return "#9673a6"
	case ir.PlaneData:
		return "#82b366"
	case ir.PlaneObservability:
		return "#d6b656"
	case ir.PlaneState:
		return "#d79b00"
	default:
		return "#6c8ebf"
	}
}

func contrastTextColor(hex string) string {
	h := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(h) != 6 {
		return "#1f2328"
	}
	rv, err1 := strconv.ParseInt(h[0:2], 16, 64)
	gv, err2 := strconv.ParseInt(h[2:4], 16, 64)
	bv, err3 := strconv.ParseInt(h[4:6], 16, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return "#1f2328"
	}
	// Relative luminance approximation.
	lum := 0.299*float64(rv) + 0.587*float64(gv) + 0.114*float64(bv)
	if lum < 150 {
		return "#ffffff"
	}
	return "#1f2328"
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
