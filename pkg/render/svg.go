package render

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/icons"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
)

func init() {
	RegisterEmitter(".drawio.svg", WriteDrawioSVG)
	RegisterDecodedEmitter(".drawio.svg", WriteDrawioSVGFromDecoded)
}

const (
	svgOuterPad      = 20
	svgPanelGap      = 30
	svgPanelHeaderH  = 36
	svgCornerRadius  = 8.0
	svgDefaultStroke = "#6c8ebf"
	svgFontFamily    = "-apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif"
)

// WriteDrawioSVG renders wb into a self-contained, GitHub-Markdown-ready pure-Go
// vector SVG with the full uncompressed <mxfile> XML embedded in the root <svg content="..."> attribute.
func WriteDrawioSVG(wb *geometry.SolvedWorkbook, opts RenderOptions) ([]byte, error) {
	if wb == nil {
		return nil, fmt.Errorf("solved workbook is nil")
	}
	mxBytes, err := WriteDrawio(wb, opts)
	if err != nil {
		return nil, fmt.Errorf("encode embedded mxfile: %w", err)
	}
	return renderSolvedWorkbookSVG(wb, string(bytes.TrimSpace(mxBytes)))
}

// WriteDrawioSVGFromDecoded renders a reconciled DecodedWorkbook into a self-contained
// pure-Go vector SVG with the full <mxfile> XML embedded in the root <svg content="..."> attribute.
func WriteDrawioSVGFromDecoded(dw *DecodedWorkbook) ([]byte, error) {
	if dw == nil {
		return nil, fmt.Errorf("decoded workbook is nil")
	}
	mxBytes, err := WriteDrawioFromDecoded(dw)
	if err != nil {
		return nil, fmt.Errorf("encode embedded mxfile: %w", err)
	}
	return renderDecodedWorkbookSVG(dw, string(bytes.TrimSpace(mxBytes)))
}

type svgPanel struct {
	title  string
	width  int
	height int
	body   string
}

func renderSolvedWorkbookSVG(wb *geometry.SolvedWorkbook, mxContent string) ([]byte, error) {
	panels := make([]svgPanel, 0, len(wb.Views))
	usedColors := map[string]bool{
		"#333333": true,
		"#6c8ebf": true,
		"#9673a6": true,
		"#82b366": true,
		"#d6b656": true,
	}

	for i := range wb.Views {
		sv := &wb.Views[i]
		w := sv.Width
		if w <= 0 {
			w = 800
		}
		h := sv.Height
		if h <= 0 {
			h = 600
		}
		title := sv.Title
		if title == "" {
			title = sv.Type
		}
		if sv.Type != "" && !strings.Contains(strings.ToLower(title), strings.ToLower(sv.Type)) {
			title = fmt.Sprintf("%s (%s)", title, sv.Type)
		}

		var body bytes.Buffer
		renderSolvedViewContent(&body, sv, usedColors)
		panels = append(panels, svgPanel{
			title:  title,
			width:  w,
			height: h,
			body:   body.String(),
		})
	}

	return assembleSVGDocument(panels, usedColors, mxContent), nil
}

func renderSolvedViewContent(buf *bytes.Buffer, sv *geometry.SolvedView, usedColors map[string]bool) {
	// 1. Sequence phase bands (background).
	for _, pb := range sv.PhaseBands {
		renderPhaseBand(buf, pb.Rect, pb.Label)
	}

	// 2. Containers / zones / swimlanes / cloud group frames.
	for _, c := range sv.Containers {
		opacity := opacityFromMetadata(c.Metadata)
		if spec, ok := icons.Resolve(c.Icon, c.Role, c.NetworkZone, c.Label, c.Sublabel, c.Metadata, true); ok && spec.DrawioGroupStyle != "" {
			icons.RenderSVGGroupFrame(buf, c.Rect, spec, formatGroupHeader(c.Label, c.Sublabel), opacityAttr(opacity))
			continue
		}
		fill := layout.ColorForRole(c.Role, c.Plane)
		stroke := strokeColorForPlane(c.Plane)
		dashed := c.Plane == ir.PlaneExternal ||
			c.Role == "zone" ||
			c.Role == "vpc" ||
			c.Role == "subnet"
		renderBox(
			buf,
			c.Rect,
			fill,
			stroke,
			dashed,
			true,
			opacity,
			8,
			c.Label,
			c.Sublabel,
			true,
		)
	}

	// 3. Sequence lifelines and activation bars.
	for _, ll := range sv.Lifelines {
		fill := layout.ColorForRole(ll.Role, ll.Plane)
		stroke := strokeColorForPlane(ll.Plane)
		renderBox(
			buf,
			ll.HeaderRect,
			fill,
			stroke,
			ll.Plane == ir.PlaneExternal,
			true,
			1.0,
			8,
			ll.Label,
			ll.Sublabel,
			false,
		)
		topY := ll.TopY
		if topY <= 0 {
			topY = ll.HeaderRect.Bottom()
		}
		if ll.BottomY > topY {
			fmt.Fprintf(
				buf,
				`  <line x1="%d" y1="%d" x2="%d" y2="%d" stroke="#666666" stroke-width="1.5" stroke-dasharray="5,5"/>`+"\n",
				ll.X, topY, ll.X, ll.BottomY,
			)
		}
	}
	for _, ab := range sv.Activations {
		renderBox(buf, ab.Rect, "#dae8fc", "#6c8ebf", false, false, 1.0, 2, "", "", false)
	}

	// 4. Positioned leaf nodes (pure cloud icons with bottom label, cylinders, or rounded boxes).
	for _, n := range sv.Nodes {
		opacity := opacityFromMetadata(n.Metadata)
		if spec, ok := icons.Resolve(n.Icon, n.Role, n.NetworkZone, n.Label, n.Sublabel, n.Metadata, false); ok {
			icons.RenderSVGLeafIcon(buf, n.Rect, spec, opacityAttr(opacity))
			renderBelowIconLabel(buf, n.Rect, n.Label, n.Sublabel, opacity)
			continue
		}
		fill := layout.ColorForRole(n.Role, n.Plane)
		stroke := strokeColorForPlane(n.Plane)
		lowerRole := strings.ToLower(strings.TrimSpace(n.Role))
		dashed := lowerRole == "external" || lowerRole == "client" || n.Plane == ir.PlaneExternal

		if lowerRole == "database" || lowerRole == "store" {
			renderCylinder(buf, n.Rect, fill, stroke, opacity, n.Label, n.Sublabel)
			continue
		}
		renderBox(buf, n.Rect, fill, stroke, dashed, true, opacity, 10, n.Label, n.Sublabel, false)
	}

	// 5. Orthogonal edges + arrowheads + pill labels.
	nodeMap := make(map[string]geometry.Rect, len(sv.Nodes)+len(sv.Containers)+len(sv.Lifelines))
	lifelineIDs := make(map[string]bool, len(sv.Lifelines))
	for _, c := range sv.Containers {
		nodeMap[c.ID] = c.Rect
	}
	for _, n := range sv.Nodes {
		nodeMap[n.ID] = n.Rect
	}
	for _, ll := range sv.Lifelines {
		nodeMap[ll.NodeID] = ll.HeaderRect
		lifelineIDs[ll.NodeID] = true
	}

	for _, e := range sv.Edges {
		poly := buildSolvedEdgePolyline(e, nodeMap, lifelineIDs)
		if len(poly) < 2 {
			continue
		}
		stroke := edgeStrokeColor(e.Kind)
		usedColors[stroke] = true
		label := formatEdgeLabel(e.Label, e.Protocol)
		renderOrthogonalEdge(buf, poly, stroke, e.Dashed, true, 1.0, label, e.LabelPos)
	}

	// 6. Auto-generated Legend.
	if len(sv.Legend) >= 3 && sv.LegendRect != nil {
		renderSolvedLegend(buf, *sv.LegendRect, sv.Legend)
	}
}

func renderDecodedWorkbookSVG(dw *DecodedWorkbook, mxContent string) ([]byte, error) {
	panels := make([]svgPanel, 0, len(dw.Diagrams))
	usedColors := map[string]bool{
		"#333333": true,
		"#6c8ebf": true,
		"#9673a6": true,
		"#82b366": true,
		"#d6b656": true,
	}

	for i := range dw.Diagrams {
		diag := &dw.Diagrams[i]
		w := diag.Width
		h := diag.Height
		if w <= 0 || h <= 0 {
			cw, ch := inferDecodedBounds(diag)
			if w <= 0 {
				w = cw
			}
			if h <= 0 {
				h = ch
			}
		}
		title := diag.Name
		if title == "" {
			title = diag.ID
		}
		if title == "" {
			title = fmt.Sprintf("View %d", i+1)
		}

		var body bytes.Buffer
		renderDecodedDiagramContent(&body, diag, usedColors)
		panels = append(panels, svgPanel{
			title:  title,
			width:  w,
			height: h,
			body:   body.String(),
		})
	}

	return assembleSVGDocument(panels, usedColors, mxContent), nil
}

func renderDecodedDiagramContent(buf *bytes.Buffer, diag *DecodedDiagram, usedColors map[string]bool) {
	cellByID := make(map[string]DecodedCell, len(diag.Cells))
	for _, c := range diag.Cells {
		cellByID[c.ID] = c
	}

	absRects := computeDecodedAbsRects(diag.Cells, cellByID)

	// Render vertices first (containers/phases/legend before leaf nodes so containers stay behind).
	var containers []DecodedCell
	var leaves []DecodedCell
	var edges []DecodedCell

	lifelineIDs := make(map[string]bool)
	for _, c := range diag.Cells {
		if c.ID == "0" || c.ID == "1" {
			continue
		}
		if c.Edge {
			edges = append(edges, c)
			continue
		}
		if !c.Vertex {
			continue
		}
		style := parseDrawioStyle(c.Style)
		if strings.EqualFold(style["shape"], "umllifeline") {
			lifelineIDs[c.ID] = true
		}
		isSwimlane := hasStyleFlag(style, "swimlane") ||
			hasStyleFlag(style, "container") ||
			strings.HasPrefix(strings.ToLower(style["shape"]), "mxgraph.aws4.group") ||
			strings.HasPrefix(c.ID, "phase_") ||
			c.ID == "legend_box"
		if isSwimlane && !strings.EqualFold(style["shape"], "umllifeline") {
			containers = append(containers, c)
		} else {
			leaves = append(leaves, c)
		}
	}

	// Sort containers by nesting depth so parent containers always render behind child containers.
	depthOf := func(id string) int {
		depth := 0
		curr := id
		seen := map[string]bool{}
		for curr != "" && curr != "0" && curr != "1" && !seen[curr] {
			seen[curr] = true
			c, ok := cellByID[curr]
			if !ok {
				break
			}
			curr = c.Parent
			depth++
		}
		return depth
	}
	sort.SliceStable(containers, func(i, j int) bool {
		return depthOf(containers[i].ID) < depthOf(containers[j].ID)
	})

	for _, c := range containers {
		renderDecodedVertex(buf, c, absRects[c.ID])
	}
	for _, c := range leaves {
		renderDecodedVertex(buf, c, absRects[c.ID])
	}

	for _, e := range edges {
		style := parseDrawioStyle(e.Style)
		poly := buildDecodedEdgePolyline(e, style, absRects, lifelineIDs)
		if len(poly) < 2 {
			continue
		}
		stroke := styleColor(style, "strokeColor", "#333333")
		usedColors[stroke] = true
		dashed := style["dashed"] == "1"
		hasArrow := style["endArrow"] != "none"
		opacity := decodedCellOpacity(e, style)
		renderOrthogonalEdge(buf, poly, stroke, dashed, hasArrow, opacity, e.Value, decodeEdgeLabelPos(poly, e.Geometry))
	}
}

func renderDecodedVertex(buf *bytes.Buffer, cell DecodedCell, rect geometry.Rect) {
	if rect.W <= 0 || rect.H <= 0 {
		return
	}
	style := parseDrawioStyle(cell.Style)
	fill := styleColor(style, "fillColor", "#dae8fc")
	stroke := styleColor(style, "strokeColor", svgDefaultStroke)
	dashed := style["dashed"] == "1"
	opacity := decodedCellOpacity(cell, style)
	shape := strings.ToLower(style["shape"])

	if shape == "umllifeline" {
		headerH := 50
		if rect.H < 100 {
			headerH = max(30, rect.H/2)
		}
		headerRect := geometry.Rect{X: rect.X, Y: rect.Y, W: rect.W, H: headerH}
		renderBox(buf, headerRect, fill, stroke, dashed, true, opacity, 8, cell.Value, "", false)
		cx := rect.X + rect.W/2
		fmt.Fprintf(
			buf,
			`  <line x1="%d" y1="%d" x2="%d" y2="%d" stroke="#666666" stroke-width="1.5" stroke-dasharray="5,5"%s/>`+"\n",
			cx, headerRect.Bottom(), cx, rect.Bottom(), opacityAttr(opacity),
		)
		return
	}

	if strings.HasPrefix(shape, "cylinder") {
		renderCylinder(buf, rect, fill, stroke, opacity, cell.Value, "")
		return
	}

	if strings.HasPrefix(cell.ID, "phase_") {
		renderPhaseBand(buf, rect, cell.Value)
		return
	}

	isContainer := hasStyleFlag(style, "swimlane") ||
		hasStyleFlag(style, "container") ||
		strings.HasPrefix(shape, "mxgraph.aws4.group") ||
		cell.ID == "legend_box"

	// Render cloud/IaC icon frames and pure icon tiles when present in data-icon or stencil style.
	iconID := strings.TrimSpace(cell.DataAttrs["data-icon"])
	if iconID == "" && (strings.HasPrefix(shape, "mxgraph.aws4.") || strings.HasPrefix(shape, "mxgraph.kubernetes.") || strings.HasPrefix(strings.ToLower(style["image"]), "img/lib/azure2/")) {
		iconID = cell.DataAttrs["data-role"]
	}
	if iconID != "" && cell.ID != "legend_box" {
		if spec, ok := icons.LookupByID(iconID); ok {
			if isContainer && spec.DrawioGroupStyle != "" {
				icons.RenderSVGGroupFrame(buf, rect, spec, strings.Join(splitLabelLines(cell.Value), " "), opacityAttr(opacity))
				return
			}
			if !isContainer {
				icons.RenderSVGLeafIcon(buf, rect, spec, opacityAttr(opacity))
				renderBelowIconLabel(buf, rect, cell.Value, "", opacity)
				return
			}
		}
	}

	rx := 0
	if style["rounded"] == "1" || isContainer {
		rx = 8
		if arc, err := strconv.Atoi(style["arcSize"]); err == nil && arc > 0 {
			rx = max(4, min(14, arc))
		}
	}
	isHeaderTop := isContainer || strings.EqualFold(style["verticalAlign"], "top")
	bold := isHeaderTop || strings.Contains(style["fontStyle"], "1")
	headerH := 30
	if s, err := strconv.Atoi(style["startSize"]); err == nil && s > 0 {
		headerH = s
	}
	renderBoxWithHeaderHeight(buf, rect, fill, stroke, dashed, bold, opacity, rx, cell.Value, "", isHeaderTop, headerH)
}

func computeDecodedAbsRects(cells []DecodedCell, byID map[string]DecodedCell) map[string]geometry.Rect {
	rects := make(map[string]geometry.Rect, len(cells))
	var resolve func(id string, depth int) (int, int)
	resolve = func(id string, depth int) (int, int) {
		if id == "" || id == "0" || id == "1" || depth > 16 {
			return 0, 0
		}
		c, ok := byID[id]
		if !ok || c.Geometry == nil || c.Geometry.Relative {
			return 0, 0
		}
		px, py := resolve(c.Parent, depth+1)
		return px + int(math.Round(c.Geometry.X)), py + int(math.Round(c.Geometry.Y))
	}

	for _, c := range cells {
		if !c.Vertex || c.Geometry == nil || c.Geometry.Relative {
			continue
		}
		ax, ay := resolve(c.ID, 0)
		rects[c.ID] = geometry.Rect{
			X: ax,
			Y: ay,
			W: int(math.Round(c.Geometry.Width)),
			H: int(math.Round(c.Geometry.Height)),
		}
	}
	return rects
}

func inferDecodedBounds(diag *DecodedDiagram) (int, int) {
	cellByID := make(map[string]DecodedCell, len(diag.Cells))
	for _, c := range diag.Cells {
		cellByID[c.ID] = c
	}
	rects := computeDecodedAbsRects(diag.Cells, cellByID)
	maxW, maxH := 800, 600
	for _, r := range rects {
		if r.Right()+40 > maxW {
			maxW = r.Right() + 40
		}
		if r.Bottom()+40 > maxH {
			maxH = r.Bottom() + 40
		}
	}
	for _, c := range diag.Cells {
		for _, pt := range c.Points {
			if pt.X+40 > maxW {
				maxW = pt.X + 40
			}
			if pt.Y+40 > maxH {
				maxH = pt.Y + 40
			}
		}
	}
	return maxW, maxH
}

func assembleSVGDocument(panels []svgPanel, usedColors map[string]bool, mxContent string) []byte {
	if len(panels) == 0 {
		panels = []svgPanel{{title: "Empty Diagram", width: 640, height: 240, body: ""}}
	}

	maxPanelW := 0
	totalH := svgOuterPad
	for i, p := range panels {
		if p.width > maxPanelW {
			maxPanelW = p.width
		}
		totalH += svgPanelHeaderH + p.height
		if i < len(panels)-1 {
			totalH += svgPanelGap
		}
	}
	totalH += svgOuterPad
	totalW := maxPanelW + 2*svgOuterPad

	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	fmt.Fprintf(
		&buf,
		`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" version="1.1" width="%d" height="%d" viewBox="0 0 %d %d" style="background-color:#ffffff;" content="%s">`+"\n",
		totalW,
		totalH,
		totalW,
		totalH,
		xmlEscape(mxContent),
	)

	// Arrowhead markers per color so arrowheads match edge strokes on GitHub Markdown.
	buf.WriteString("  <defs>\n")
	colors := make([]string, 0, len(usedColors))
	for c := range usedColors {
		colors = append(colors, c)
	}
	sort.Strings(colors)
	for _, c := range colors {
		id := markerIDForColor(c)
		fmt.Fprintf(
			&buf,
			`    <marker id="%s" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M 0 1 L 10 5 L 0 9 z" fill="%s"/></marker>`+"\n",
			id,
			xmlEscape(c),
		)
	}
	buf.WriteString("  </defs>\n")

	fmt.Fprintf(&buf, `  <rect x="0" y="0" width="%d" height="%d" fill="#ffffff"/>`+"\n", totalW, totalH)

	curY := svgOuterPad
	for _, p := range panels {
		panelW := maxPanelW
		if len(panels) == 1 {
			panelW = p.width
		}
		panelH := svgPanelHeaderH + p.height

		// Panel card and header.
		fmt.Fprintf(
			&buf,
			`  <g transform="translate(%d,%d)">`+"\n",
			svgOuterPad,
			curY,
		)
		fmt.Fprintf(
			&buf,
			`    <rect x="0" y="0" width="%d" height="%d" rx="8" ry="8" fill="#ffffff" stroke="#d0d7de" stroke-width="1"/>`+"\n",
			panelW,
			panelH,
		)
		fmt.Fprintf(
			&buf,
			`    <path d="M 0 8 Q 0 0 8 0 L %d 0 Q %d 0 %d 8 L %d %d L 0 %d Z" fill="#f6f8fa" stroke="#d0d7de" stroke-width="1"/>`+"\n",
			panelW-8,
			panelW,
			panelW,
			panelW,
			svgPanelHeaderH,
			svgPanelHeaderH,
		)
		fmt.Fprintf(
			&buf,
			`    <text x="14" y="23" font-family="%s" font-size="13" font-weight="700" fill="#24292f">%s</text>`+"\n",
			svgFontFamily,
			xmlEscape(p.title),
		)
		fmt.Fprintf(&buf, `    <g transform="translate(0,%d)">`+"\n", svgPanelHeaderH)
		buf.WriteString(p.body)
		buf.WriteString("    </g>\n")
		buf.WriteString("  </g>\n")

		curY += panelH + svgPanelGap
	}

	buf.WriteString("</svg>\n")
	return buf.Bytes()
}

func renderPhaseBand(buf *bytes.Buffer, r geometry.Rect, label string) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	fmt.Fprintf(
		buf,
		`  <rect x="%d" y="%d" width="%d" height="%d" fill="#f8f9fa" stroke="#dee2e6" stroke-width="1.2" stroke-dasharray="6,4"/>`+"\n",
		r.X, r.Y, r.W, r.H,
	)
	if strings.TrimSpace(label) != "" {
		fmt.Fprintf(
			buf,
			`  <text x="%d" y="%d" font-family="%s" font-size="11" font-weight="700" fill="#57606a">%s</text>`+"\n",
			r.X+10, r.Y+18, svgFontFamily, xmlEscape(label),
		)
	}
}

func renderBox(
	buf *bytes.Buffer,
	r geometry.Rect,
	fill, stroke string,
	dashed bool,
	boldTitle bool,
	opacity float64,
	rx int,
	label, sublabel string,
	topHeader bool,
) {
	renderBoxWithHeaderHeight(buf, r, fill, stroke, dashed, boldTitle, opacity, rx, label, sublabel, topHeader, 30)
}

func renderBoxWithHeaderHeight(
	buf *bytes.Buffer,
	r geometry.Rect,
	fill, stroke string,
	dashed bool,
	boldTitle bool,
	opacity float64,
	rx int,
	label, sublabel string,
	topHeader bool,
	headerH int,
) {
	renderBoxWithTextColor(buf, r, fill, stroke, dashed, boldTitle, opacity, rx, label, sublabel, topHeader, headerH, "#1f2328")
}

func renderBoxWithTextColor(
	buf *bytes.Buffer,
	r geometry.Rect,
	fill, stroke string,
	dashed bool,
	boldTitle bool,
	opacity float64,
	rx int,
	label, sublabel string,
	topHeader bool,
	headerH int,
	textColor string,
) {
	dashAttr := ""
	if dashed {
		dashAttr = ` stroke-dasharray="6,4"`
	}
	opAttr := opacityAttr(opacity)
	rxAttr := ""
	if rx > 0 {
		rxAttr = fmt.Sprintf(` rx="%d" ry="%d"`, rx, rx)
	}

	fmt.Fprintf(
		buf,
		`  <rect x="%d" y="%d" width="%d" height="%d"%s fill="%s" stroke="%s" stroke-width="1.5"%s%s/>`+"\n",
		r.X, r.Y, r.W, r.H, rxAttr, xmlEscape(fill), xmlEscape(stroke), dashAttr, opAttr,
	)

	if topHeader && (label != "" || sublabel != "") {
		if headerH <= 0 {
			headerH = 30
		}
		fmt.Fprintf(
			buf,
			`  <line x1="%d" y1="%d" x2="%d" y2="%d" stroke="%s" stroke-width="1" opacity="0.6"%s/>`+"\n",
			r.X, r.Y+headerH, r.Right(), r.Y+headerH, xmlEscape(stroke), opAttr,
		)
		text := label
		if sublabel != "" {
			text = label + " — " + sublabel
		}
		lines := splitLabelLines(text)
		headerText := lines[0]
		if len(lines) > 1 {
			headerText = strings.Join(lines, " ")
		}
		textY := r.Y + max(16, headerH-10)
		fmt.Fprintf(
			buf,
			`  <text x="%d" y="%d" font-family="%s" font-size="12" font-weight="700" fill="%s"%s>%s</text>`+"\n",
			r.X+12, textY, svgFontFamily, xmlEscape(textColor), opAttr, xmlEscape(headerText),
		)
		return
	}

	renderCenteredLabelWithColor(buf, r, label, sublabel, boldTitle, opacity, 0, textColor)
}

func renderCylinder(
	buf *bytes.Buffer,
	r geometry.Rect,
	fill, stroke string,
	opacity float64,
	label, sublabel string,
) {
	ry := min(10, max(6, r.H/7))
	cx := r.X + r.W/2
	opAttr := opacityAttr(opacity)

	// Cylinder body path + top ellipse cap.
	fmt.Fprintf(
		buf,
		`  <path d="M %d %d L %d %d A %d %d 0 0 0 %d %d L %d %d Z" fill="%s" stroke="%s" stroke-width="1.5"%s/>`+"\n",
		r.X, r.Y+ry,
		r.X, r.Bottom()-ry,
		r.W/2, ry,
		r.Right(), r.Bottom()-ry,
		r.Right(), r.Y+ry,
		xmlEscape(fill), xmlEscape(stroke), opAttr,
	)
	fmt.Fprintf(
		buf,
		`  <ellipse cx="%d" cy="%d" rx="%d" ry="%d" fill="%s" stroke="%s" stroke-width="1.5"%s/>`+"\n",
		cx, r.Y+ry, r.W/2, ry, xmlEscape(fill), xmlEscape(stroke), opAttr,
	)

	renderCenteredLabel(buf, r, label, sublabel, true, opacity, ry/2)
}

func renderBelowIconLabel(buf *bytes.Buffer, r geometry.Rect, label, sublabel string, opacity float64) {
	var lines []string
	if label != "" {
		lines = append(lines, splitLabelLines(label)...)
	}
	if sublabel != "" {
		lines = append(lines, splitLabelLines(sublabel)...)
	}
	if len(lines) == 0 {
		return
	}

	const lineH = 14
	cx := r.X + r.W/2
	startY := r.Bottom() + 14
	opAttr := opacityAttr(opacity)

	fmt.Fprintf(
		buf,
		`  <text x="%d" y="%d" text-anchor="middle" font-family="%s" fill="#232F3E"%s>`,
		cx, startY, svgFontFamily, opAttr,
	)
	for i, line := range lines {
		dy := 0
		if i > 0 {
			dy = lineH
		}
		weight := "400"
		fontSize := 10
		fillAttr := ` fill="#545B64"`
		if i == 0 {
			weight = "700"
			fontSize = 11
			fillAttr = ""
		}
		fmt.Fprintf(
			buf,
			`<tspan x="%d" dy="%d" font-size="%d" font-weight="%s"%s>%s</tspan>`,
			cx, dy, fontSize, weight, fillAttr, xmlEscape(line),
		)
	}
	buf.WriteString("</text>\n")
}

func renderCenteredLabel(
	buf *bytes.Buffer,
	r geometry.Rect,
	label, sublabel string,
	boldFirst bool,
	opacity float64,
	yOffset int,
) {
	renderCenteredLabelWithColor(buf, r, label, sublabel, boldFirst, opacity, yOffset, "#1f2328")
}

func renderCenteredLabelWithColor(
	buf *bytes.Buffer,
	r geometry.Rect,
	label, sublabel string,
	boldFirst bool,
	opacity float64,
	yOffset int,
	textColor string,
) {
	var lines []string
	if label != "" {
		lines = append(lines, splitLabelLines(label)...)
	}
	if sublabel != "" {
		lines = append(lines, splitLabelLines(sublabel)...)
	}
	if len(lines) == 0 {
		return
	}

	const lineH = 16
	cx := r.X + r.W/2
	totalTextH := len(lines) * lineH
	startY := r.Y + (r.H-totalTextH)/2 + 12 + yOffset
	opAttr := opacityAttr(opacity)

	fmt.Fprintf(
		buf,
		`  <text x="%d" y="%d" text-anchor="middle" font-family="%s" fill="%s"%s>`,
		cx, startY, svgFontFamily, xmlEscape(textColor), opAttr,
	)
	for i, line := range lines {
		dy := 0
		if i > 0 {
			dy = lineH
		}
		weight := "400"
		fontSize := 11
		fillAttr := ""
		if i == 0 {
			fontSize = 12
			if boldFirst {
				weight = "600"
			}
		} else {
			fillAttr = ` fill="#57606a"`
		}
		fmt.Fprintf(
			buf,
			`<tspan x="%d" dy="%d" font-size="%d" font-weight="%s"%s>%s</tspan>`,
			cx, dy, fontSize, weight, fillAttr, xmlEscape(line),
		)
	}
	buf.WriteString("</text>\n")
}

func renderOrthogonalEdge(
	buf *bytes.Buffer,
	poly []geometry.Point,
	stroke string,
	dashed bool,
	hasArrow bool,
	opacity float64,
	label string,
	labelPos *geometry.Point,
) {
	d := orthogonalRoundedPath(poly, svgCornerRadius)
	if d == "" {
		return
	}
	dashAttr := ""
	if dashed {
		dashAttr = ` stroke-dasharray="6,4"`
	}
	markerAttr := ""
	if hasArrow {
		markerAttr = fmt.Sprintf(` marker-end="url(#%s)"`, markerIDForColor(stroke))
	}
	opAttr := opacityAttr(opacity)

	fmt.Fprintf(
		buf,
		`  <path d="%s" fill="none" stroke="%s" stroke-width="1.6" stroke-linejoin="round"%s%s%s/>`+"\n",
		d, xmlEscape(stroke), dashAttr, markerAttr, opAttr,
	)

	if strings.TrimSpace(label) == "" {
		return
	}

	lx, ly := polylineLabelAnchor(poly, labelPos)
	lines := splitLabelLines(label)
	maxChars := 0
	for _, l := range lines {
		if len(l) > maxChars {
			maxChars = len(l)
		}
	}
	pillW := max(40, min(220, maxChars*7+14))
	pillH := len(lines)*14 + 6
	pillX := lx - pillW/2
	pillY := ly - pillH/2

	fmt.Fprintf(
		buf,
		`  <rect x="%d" y="%d" width="%d" height="%d" rx="4" ry="4" fill="#ffffff" fill-opacity="0.92" stroke="%s" stroke-width="0.6" stroke-opacity="0.5"%s/>`+"\n",
		pillX, pillY, pillW, pillH, xmlEscape(stroke), opAttr,
	)
	fmt.Fprintf(
		buf,
		`  <text x="%d" y="%d" text-anchor="middle" font-family="%s" font-size="11" fill="#24292f"%s>`,
		lx, pillY+14, svgFontFamily, opAttr,
	)
	for i, line := range lines {
		dy := 0
		if i > 0 {
			dy = 14
		}
		fmt.Fprintf(buf, `<tspan x="%d" dy="%d">%s</tspan>`, lx, dy, xmlEscape(line))
	}
	buf.WriteString("</text>\n")
}

func renderSolvedLegend(buf *bytes.Buffer, lr geometry.Rect, items []geometry.LegendItem) {
	renderBoxWithHeaderHeight(buf, lr, "#ffffff", "#999999", false, true, 1.0, 8, "Legend", "", true, 24)
	cols := min(len(items), 4)
	for idx, item := range items {
		col := idx % cols
		row := idx / cols
		ix := lr.X + 10 + col*140
		iy := lr.Y + 30 + row*30
		itemRect := geometry.Rect{X: ix, Y: iy, W: 120, H: 20}
		txtColor := contrastTextColor(item.Color)
		renderBoxWithTextColor(buf, itemRect, item.Color, "#666666", false, false, 1.0, 6, item.Label, "", false, 30, txtColor)
	}
}

func orthogonalRoundedPath(pts []geometry.Point, radius float64) string {
	clean := simplifyOrthogonalPoints(pts)
	if len(clean) < 2 {
		return ""
	}
	if len(clean) == 2 {
		return fmt.Sprintf("M %d %d L %d %d", clean[0].X, clean[0].Y, clean[1].X, clean[1].Y)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "M %d %d", clean[0].X, clean[0].Y)

	for i := 1; i < len(clean)-1; i++ {
		prev := clean[i-1]
		curr := clean[i]
		next := clean[i+1]

		dx1, dy1 := float64(curr.X-prev.X), float64(curr.Y-prev.Y)
		dx2, dy2 := float64(next.X-curr.X), float64(next.Y-curr.Y)
		len1 := math.Hypot(dx1, dy1)
		len2 := math.Hypot(dx2, dy2)
		r := math.Min(radius, math.Min(len1/2.0, len2/2.0))

		if r <= 0.5 || len1 == 0 || len2 == 0 {
			fmt.Fprintf(&b, " L %d %d", curr.X, curr.Y)
			continue
		}

		bx := float64(curr.X) - (dx1/len1)*r
		by := float64(curr.Y) - (dy1/len1)*r
		ax := float64(curr.X) + (dx2/len2)*r
		ay := float64(curr.Y) + (dy2/len2)*r

		fmt.Fprintf(
			&b,
			" L %s %s Q %d %d %s %s",
			formatSVGCoord(bx), formatSVGCoord(by),
			curr.X, curr.Y,
			formatSVGCoord(ax), formatSVGCoord(ay),
		)
	}

	last := clean[len(clean)-1]
	fmt.Fprintf(&b, " L %d %d", last.X, last.Y)
	return b.String()
}

func simplifyOrthogonalPoints(pts []geometry.Point) []geometry.Point {
	dedup := make([]geometry.Point, 0, len(pts))
	for _, p := range pts {
		if len(dedup) == 0 || dedup[len(dedup)-1] != p {
			dedup = append(dedup, p)
		}
	}
	if len(dedup) <= 2 {
		return dedup
	}

	out := make([]geometry.Point, 0, len(dedup))
	out = append(out, dedup[0])
	for i := 1; i < len(dedup)-1; i++ {
		a := out[len(out)-1]
		b := dedup[i]
		c := dedup[i+1]
		collinearX := a.X == b.X && b.X == c.X
		collinearY := a.Y == b.Y && b.Y == c.Y
		if collinearX || collinearY {
			continue
		}
		out = append(out, b)
	}
	out = append(out, dedup[len(dedup)-1])
	return out
}

func buildSolvedEdgePolyline(e geometry.RoutedEdge, rects map[string]geometry.Rect, lifelineIDs map[string]bool) []geometry.Point {
	var pts []geometry.Point
	srcIsLifeline := lifelineIDs[e.Source] && len(e.Waypoints) >= 2
	dstIsLifeline := lifelineIDs[e.Target] && len(e.Waypoints) >= 2

	if !srcIsLifeline {
		if sr, ok := rects[e.Source]; ok {
			start := sr.PortPoint(e.ExitX, e.ExitY)
			pts = append(pts, start)
		}
	}
	for _, wp := range e.Waypoints {
		if len(pts) == 0 || pts[len(pts)-1] != wp {
			pts = append(pts, wp)
		}
	}
	if !dstIsLifeline {
		if dr, ok := rects[e.Target]; ok {
			end := dr.PortPoint(e.EntryX, e.EntryY)
			if len(pts) == 0 || pts[len(pts)-1] != end {
				pts = append(pts, end)
			}
		}
	}
	return pts
}

func buildDecodedEdgePolyline(
	e DecodedCell,
	style map[string]string,
	rects map[string]geometry.Rect,
	lifelineIDs map[string]bool,
) []geometry.Point {
	srcRect, okSrc := rects[e.Source]
	dstRect, okDst := rects[e.Target]

	if !okSrc || !okDst {
		return slices.Clone(e.Points)
	}

	srcIsLifeline := lifelineIDs[e.Source] && len(e.Points) >= 2
	dstIsLifeline := lifelineIDs[e.Target] && len(e.Points) >= 2

	if srcIsLifeline && dstIsLifeline {
		pts := make([]geometry.Point, 0, len(e.Points))
		for _, wp := range e.Points {
			if len(pts) == 0 || pts[len(pts)-1] != wp {
				pts = append(pts, wp)
			}
		}
		return pts
	}

	exitX, hasExitX := parseStyleFloat(style, "exitX")
	exitY, hasExitY := parseStyleFloat(style, "exitY")
	entryX, hasEntryX := parseStyleFloat(style, "entryX")
	entryY, hasEntryY := parseStyleFloat(style, "entryY")

	if !hasExitX || !hasExitY || !hasEntryX || !hasEntryY {
		sc := srcRect.Center()
		dc := dstRect.Center()
		if !hasExitX || !hasExitY {
			if absInt(dc.Y-sc.Y) >= absInt(dc.X-sc.X) {
				if dc.Y >= sc.Y {
					exitX, exitY = 0.5, 1.0
				} else {
					exitX, exitY = 0.5, 0.0
				}
			} else if dc.X >= sc.X {
				exitX, exitY = 1.0, 0.5
			} else {
				exitX, exitY = 0.0, 0.5
			}
		}
		if !hasEntryX || !hasEntryY {
			if absInt(dc.Y-sc.Y) >= absInt(dc.X-sc.X) {
				if dc.Y >= sc.Y {
					entryX, entryY = 0.5, 0.0
				} else {
					entryX, entryY = 0.5, 1.0
				}
			} else if dc.X >= sc.X {
				entryX, entryY = 0.0, 0.5
			} else {
				entryX, entryY = 1.0, 0.5
			}
		}
	}

	start := srcRect.PortPoint(exitX, exitY)
	end := dstRect.PortPoint(entryX, entryY)

	if len(e.Points) == 0 && start.X != end.X && start.Y != end.Y {
		midY := geometry.Snap((start.Y + end.Y) / 2)
		return []geometry.Point{
			start,
			{X: start.X, Y: midY},
			{X: end.X, Y: midY},
			end,
		}
	}

	pts := make([]geometry.Point, 0, len(e.Points)+2)
	if !srcIsLifeline {
		pts = append(pts, start)
	}
	for _, wp := range e.Points {
		if len(pts) == 0 || pts[len(pts)-1] != wp {
			pts = append(pts, wp)
		}
	}
	if !dstIsLifeline && (len(pts) == 0 || pts[len(pts)-1] != end) {
		pts = append(pts, end)
	}
	return pts
}

func polylineLabelAnchor(poly []geometry.Point, hint *geometry.Point) (int, int) {
	if hint != nil {
		return hint.X, hint.Y
	}
	if len(poly) < 2 {
		return 0, 0
	}
	bestIdx := 0
	bestLen := -1
	for i := 0; i < len(poly)-1; i++ {
		segLen := absInt(poly[i+1].X-poly[i].X) + absInt(poly[i+1].Y-poly[i].Y)
		if segLen > bestLen {
			bestLen = segLen
			bestIdx = i
		}
	}
	return (poly[bestIdx].X + poly[bestIdx+1].X) / 2, (poly[bestIdx].Y + poly[bestIdx+1].Y) / 2
}

func edgeStrokeColor(kind string) string {
	switch kind {
	case ir.KindControl, ir.KindConfig:
		return "#9673a6"
	case ir.KindObserve:
		return "#d6b656"
	case ir.KindData, ir.KindSync:
		return "#6c8ebf"
	case ir.KindAsync:
		return "#82b366"
	default:
		return "#333333"
	}
}

func markerIDForColor(hex string) string {
	cleaned := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(hex)), "#")
	if cleaned == "" {
		cleaned = "333333"
	}
	var b strings.Builder
	b.WriteString("arrow-")
	for i := 0; i < len(cleaned); i++ {
		ch := cleaned[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			b.WriteByte(ch)
		}
	}
	return b.String()
}

func parseDrawioStyle(style string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(style, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, found := strings.Cut(part, "=")
		if !found {
			out[part] = "1"
			continue
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out
}

func hasStyleFlag(style map[string]string, key string) bool {
	val, ok := style[key]
	return ok && val != "0" && val != "false"
}

func styleColor(style map[string]string, key, fallback string) string {
	val := strings.TrimSpace(style[key])
	if val == "" || strings.EqualFold(val, "none") {
		return fallback
	}
	if !strings.HasPrefix(val, "#") && len(val) == 6 {
		return "#" + val
	}
	return val
}

func parseStyleFloat(style map[string]string, key string) (float64, bool) {
	raw, ok := style[key]
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func opacityFromMetadata(meta map[string]string) float64 {
	if len(meta) == 0 {
		return 1.0
	}
	if strings.EqualFold(meta["stale"], "true") {
		return 0.45
	}
	return 1.0
}

func decodedCellOpacity(cell DecodedCell, style map[string]string) float64 {
	if raw, ok := style["opacity"]; ok {
		if v, err := strconv.ParseFloat(raw, 64); err == nil {
			if v > 1.0 {
				v /= 100.0
			}
			if v < 0.05 {
				v = 0.05
			}
			if v > 1.0 {
				v = 1.0
			}
			return v
		}
	}
	if len(cell.DataAttrs) > 0 && strings.EqualFold(cell.DataAttrs["data-stale"], "true") {
		return 0.45
	}
	return 1.0
}

func opacityAttr(opacity float64) string {
	if opacity >= 0.999 {
		return ""
	}
	return fmt.Sprintf(` opacity="%s"`, strconv.FormatFloat(opacity, 'f', 2, 64))
}

func splitLabelLines(s string) []string {
	norm := strings.ReplaceAll(s, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "<br/>", "\n")
	norm = strings.ReplaceAll(norm, "<br />", "\n")
	norm = strings.ReplaceAll(norm, "<br>", "\n")
	norm = strings.ReplaceAll(norm, "<BR/>", "\n")
	norm = strings.ReplaceAll(norm, "<BR>", "\n")
	norm = strings.ReplaceAll(norm, "</div><div>", "\n")
	norm = stripSimpleHTMLTags(norm)

	rawLines := strings.Split(norm, "\n")
	lines := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	if len(lines) == 0 && strings.TrimSpace(s) != "" {
		return []string{strings.TrimSpace(s)}
	}
	return lines
}

func stripSimpleHTMLTags(s string) string {
	if !strings.ContainsRune(s, '<') {
		return s
	}
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func formatSVGCoord(v float64) string {
	return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
