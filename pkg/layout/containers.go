package layout

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/icons"
	"github.com/amanmagar/drawctl/pkg/ir"
)

const (
	containersLeftMargin = 40
	containersTopMargin  = 40
	containersRightPad   = 40
	containersBottomPad  = 40
	containersTierGap    = 90
	containersLaneGap    = 90
	leafNodeW            = 180
	leafNodeH            = 80
	iconBoxSize          = 60
	leafGapX             = 80
	leafGapY             = 70
	boxPadTop            = 50
	boxPadSide           = 30
	boxPadBottom         = 30
)

type containersSolver struct{}

func init() {
	Register(ir.ViewContainers, containersSolver{})
}

var planeDisplayNames = map[string]string{
	ir.PlaneExternal:      "External Callers",
	ir.PlaneEdge:          "Edge / Ingress",
	ir.PlaneControl:       "Control Plane",
	ir.PlaneData:          "Data Plane",
	ir.PlaneObservability: "Observability",
	ir.PlaneState:         "State / Origins",
}

// RoleColors maps semantic architectural roles to Draw.io/SVG fill hex colors.
var RoleColors = map[string]string{
	"external":      "#f5f5f5",
	"client":        "#f5f5f5",
	"gateway":       "#dae8fc",
	"ingress":       "#dae8fc",
	"service":       "#dae8fc",
	"control":       "#e1d5e7",
	"controller":    "#e1d5e7",
	"scheduler":     "#e1d5e7",
	"worker":        "#d5e8d4",
	"proxy":         "#d5e8d4",
	"queue":         "#fff2cc",
	"broker":        "#fff2cc",
	"store":         "#ffe6cc",
	"database":      "#ffe6cc",
	"cache":         "#ffe6cc",
	"secret_store":  "#f8cecc",
	"observer":      "#fff2cc",
	"observability": "#fff2cc",
	"metrics":       "#fff2cc",
	"container":     "#f8f9fa",
	"swimlane":      "#f8f9fa",
}

// ColorForRole returns a deterministic semantic fill color hex for a role or plane.
func ColorForRole(role, plane string) string {
	if c, ok := RoleColors[strings.ToLower(strings.TrimSpace(role))]; ok {
		return c
	}
	switch plane {
	case ir.PlaneExternal:
		return "#f5f5f5"
	case ir.PlaneEdge:
		return "#dae8fc"
	case ir.PlaneControl:
		return "#e1d5e7"
	case ir.PlaneData:
		return "#d5e8d4"
	case ir.PlaneObservability:
		return "#fff2cc"
	case ir.PlaneState:
		return "#ffe6cc"
	default:
		return "#dae8fc"
	}
}

type layoutNode struct {
	irNode   ir.Node
	isBox    bool
	iconSpec *icons.IconSpec
	children []*layoutNode
	rect     geometry.Rect
}

func newLayoutNode(n ir.Node, isBox bool) *layoutNode {
	var specPtr *icons.IconSpec
	if spec, ok := icons.Resolve(n.Icon, n.Role, n.NetworkZone, n.Label, n.Sublabel, n.Metadata, isBox); ok {
		if !isBox || spec.DrawioGroupStyle != "" {
			s := spec
			specPtr = &s
		}
	}
	return &layoutNode{
		irNode:   n,
		isBox:    isBox,
		iconSpec: specPtr,
	}
}

func (containersSolver) Solve(view ir.View, _ Options) (*geometry.SolvedView, error) {
	sv := &geometry.SolvedView{
		Type:  ir.ViewContainers,
		Title: view.Title,
	}
	if sv.Title == "" {
		sv.Title = "Containers Architecture"
	}
	if len(view.Nodes) == 0 {
		return sv, nil
	}

	// Identify container nodes (any node that is a Parent or has a container-like role).
	hasChild := make(map[string]bool)
	for _, n := range view.Nodes {
		if n.Parent != "" {
			hasChild[n.Parent] = true
		}
	}

	nodeMap := make(map[string]*layoutNode, len(view.Nodes))
	ordered := make([]*layoutNode, 0, len(view.Nodes))
	for _, n := range view.Nodes {
		isBox := hasChild[n.ID] || isContainerRole(n.Role)
		ln := newLayoutNode(n, isBox)
		nodeMap[n.ID] = ln
		ordered = append(ordered, ln)
	}

	var topLevel []*layoutNode
	for _, ln := range ordered {
		if ln.irNode.Parent != "" {
			if p, ok := nodeMap[ln.irNode.Parent]; ok {
				p.children = append(p.children, ln)
				continue
			}
		}
		topLevel = append(topLevel, ln)
	}

	// Group top-level items by plane, synthesizing a plane swimlane ContainerBox
	// for internal planes that contain unparented leaf nodes (or multiple top-level items).
	byPlane := make(map[string][]*layoutNode)
	for _, ln := range topLevel {
		byPlane[ln.irNode.Plane] = append(byPlane[ln.irNode.Plane], ln)
	}

	planeGroup := func(plane string) *layoutNode {
		items := byPlane[plane]
		if len(items) == 0 {
			return nil
		}
		if plane == ir.PlaneExternal {
			if len(items) == 1 {
				return items[0]
			}
			// Wrap multiple external actors in a clean External tier row without forcing a heavy box,
			// or treat as an unboxed horizontal row. We handle external row directly below.
			return nil
		}
		// If there is exactly one explicit ContainerBox in this plane, use it directly.
		if len(items) == 1 && items[0].isBox {
			return items[0]
		}
		// Otherwise wrap in a deterministic swimlane ContainerBox for the plane.
		prov := collectUniqueProvenance(items)
		return &layoutNode{
			irNode: ir.Node{
				ID:         "swimlane_" + plane,
				Label:      planeDisplayNames[plane],
				Role:       "swimlane",
				Plane:      plane,
				Provenance: prov,
			},
			isBox:    true,
			children: items,
		}
	}

	// Compute intrinsic size of each subtree at origin (0, 0).
	for _, ln := range topLevel {
		computeSubtreeSizes(ln, view.Edges)
	}

	extItems := byPlane[ir.PlaneExternal]
	edgeGroup := planeGroup(ir.PlaneEdge)
	controlGroup := planeGroup(ir.PlaneControl)
	dataGroup := planeGroup(ir.PlaneData)
	stateGroup := planeGroup(ir.PlaneState)
	obsGroup := planeGroup(ir.PlaneObservability)

	for _, g := range []*layoutNode{edgeGroup, controlGroup, dataGroup, stateGroup, obsGroup} {
		if g != nil {
			computeSubtreeSizes(g, view.Edges)
		}
	}

	// Build tiered rows:
	// Tier 0: external items
	// Tier 1: edge
	// Tier 2: control | data (side by side)
	// Tier 3: state | observability (side by side)
	type tierRow struct {
		items []*layoutNode
		gaps  []int
		width int
		h     int
	}
	var rows []tierRow

	addRow := func(items ...*layoutNode) {
		var nonNil []*layoutNode
		for _, it := range items {
			if it != nil {
				nonNil = append(nonNil, it)
			}
		}
		if len(nonNil) == 0 {
			return
		}
		gaps := make([]int, max(0, len(nonNil)-1))
		totalW := 0
		maxH := 0
		for i, it := range nonNil {
			if i > 0 {
				g := rowItemGapX(nonNil[i-1], it, view.Edges, containersLaneGap)
				gaps[i-1] = g
				totalW += g
			}
			totalW += it.rect.W
			if it.rect.H > maxH {
				maxH = it.rect.H
			}
		}
		rows = append(rows, tierRow{items: nonNil, gaps: gaps, width: totalW, h: maxH})
	}

	addRow(extItems...)
	addRow(edgeGroup)
	addRow(controlGroup, dataGroup)
	addRow(stateGroup, obsGroup)

	maxRowW := 0
	for _, row := range rows {
		if row.width > maxRowW {
			maxRowW = row.width
		}
	}

	// Place rows centered horizontally.
	curY := containersTopMargin
	maxRight := containersLeftMargin
	maxBottom := containersTopMargin

	for _, row := range rows {
		startX := containersLeftMargin + geometry.Snap((maxRowW-row.width)/2)
		if startX < containersLeftMargin {
			startX = containersLeftMargin
		}
		curX := startX
		for i, item := range row.items {
			translateSubtree(item, curX-item.rect.X, curY-item.rect.Y)
			if item.rect.Right() > maxRight {
				maxRight = item.rect.Right()
			}
			if item.rect.Bottom() > maxBottom {
				maxBottom = item.rect.Bottom()
			}
			curX += item.rect.W
			if i < len(row.gaps) {
				curX += row.gaps[i]
			}
		}
		curY += row.h + containersTierGap
	}

	// Flatten trees into SolvedView Containers and Nodes.
	for _, row := range rows {
		for _, item := range row.items {
			flattenSubtree(item, "", sv)
		}
	}

	// Auto-generate Legend when 3+ distinct roles appear across view.Nodes.
	legendItems := BuildLegendItems(view.Nodes)
	if len(legendItems) >= 3 {
		sv.Legend = legendItems
		legendCols := min(len(legendItems), 4)
		legendRows := (len(legendItems) + legendCols - 1) / legendCols
		legendW := geometry.Snap(max(320, legendCols*140+40))
		legendH := geometry.Snap(30 + legendRows*30 + 10)
		legendRect := geometry.Rect{
			X: containersLeftMargin,
			Y: geometry.Snap(maxBottom + 50),
			W: legendW,
			H: legendH,
		}
		sv.LegendRect = &legendRect
		if legendRect.Right() > maxRight {
			maxRight = legendRect.Right()
		}
		if legendRect.Bottom() > maxBottom {
			maxBottom = legendRect.Bottom()
		}
	}

	sv.Edges = RouteOrthogonalCorridorsWithParents(view.Edges, sv.Nodes, sv.Containers)

	// Recompute canvas bounds in case routed waypoints extend slightly into outer corridors.
	for _, e := range sv.Edges {
		for _, wp := range e.Waypoints {
			if wp.X+containersRightPad > maxRight {
				maxRight = geometry.Snap(wp.X + containersRightPad)
			}
			if wp.Y+containersBottomPad > maxBottom {
				maxBottom = geometry.Snap(wp.Y + containersBottomPad)
			}
		}
	}

	sv.Width = geometry.Snap(maxRight + containersRightPad)
	sv.Height = geometry.Snap(maxBottom + containersBottomPad)
	return sv, nil
}

// BuildLegendItems returns sorted LegendItems for distinct non-empty roles in nodes
// when 3 or more distinct roles are present.
func BuildLegendItems(nodes []ir.Node) []geometry.LegendItem {
	seen := make(map[string]geometry.LegendItem)
	for _, n := range nodes {
		role := strings.ToLower(strings.TrimSpace(n.Role))
		if role == "" || role == "container" || role == "swimlane" {
			continue
		}
		if _, ok := seen[role]; ok {
			continue
		}
		color := ColorForRole(role, n.Plane)
		if spec, ok := icons.Resolve(n.Icon, n.Role, n.NetworkZone, n.Label, n.Sublabel, n.Metadata, false); ok && spec.FillColor != "" {
			color = spec.FillColor
		}
		seen[role] = geometry.LegendItem{
			Role:  role,
			Label: formatRoleLabel(role),
			Color: color,
		}
	}
	if len(seen) < 3 {
		return nil
	}
	items := make([]geometry.LegendItem, 0, len(seen))
	for _, item := range seen {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].Role < items[j].Role
	})
	return items
}

var roleAcronyms = map[string]string{
	"vpc": "VPC",
	"az":  "AZ",
	"idp": "IdP",
	"kms": "KMS",
	"iam": "IAM",
	"dns": "DNS",
	"cdn": "CDN",
	"api": "API",
	"db":  "DB",
	"lb":  "LB",
	"nat": "NAT",
	"cli": "CLI",
}

func formatRoleLabel(role string) string {
	fields := strings.FieldsFunc(strings.TrimSpace(role), func(r rune) bool {
		return r == '_' || r == '-' || r == ' '
	})
	if len(fields) == 0 {
		return role
	}
	for i, w := range fields {
		lower := strings.ToLower(w)
		if acr, ok := roleAcronyms[lower]; ok {
			fields[i] = acr
			continue
		}
		if len(lower) == 1 {
			fields[i] = strings.ToUpper(lower)
		} else {
			fields[i] = strings.ToUpper(lower[:1]) + lower[1:]
		}
	}
	return strings.Join(fields, " ")
}

func measureNodeSlot(ln *layoutNode) (int, int) {
	if !ln.isBox && ln.iconSpec != nil {
		labelLen := len([]rune(strings.TrimSpace(ln.irNode.Label)))
		subLen := len([]rune(strings.TrimSpace(ln.irNode.Sublabel)))
		rawW := max(160, min(240, max(labelLen*8+24, subLen*7+24)))
		// Round up to an even multiple of 20 so (slotW - 60) / 2 is always a multiple of 10.
		slotW := ((rawW + 19) / 20) * 20
		labelH := 40
		if subLen > 30 {
			labelH = 50
		}
		return slotW, iconBoxSize + labelH
	}
	return measureLeafNode(ln.irNode)
}

func measureLeafNode(n ir.Node) (int, int) {
	w := leafNodeW
	h := leafNodeH
	labelLen := len([]rune(strings.TrimSpace(n.Label)))
	subLen := len([]rune(strings.TrimSpace(n.Sublabel)))
	if labelLen > 18 || subLen > 21 {
		calcW := max(labelLen*8+36, subLen*7+32)
		w = geometry.Snap(min(260, max(leafNodeW, calcW)))
	}
	if subLen > 34 {
		h = 90
	}
	return w, h
}

func edgeDisplayWidth(e ir.Edge) int {
	formatted := formatRouterEdgeLabel(e.Label, e.Protocol)
	if formatted == "" {
		return 0
	}
	return min(200, len([]rune(formatted))*7+20)
}

func collectSubtreeIDs(ln *layoutNode, dst map[string]bool) {
	dst[ln.irNode.ID] = true
	for _, ch := range ln.children {
		collectSubtreeIDs(ch, dst)
	}
}

func containerColGapX(children []*layoutNode, edges []ir.Edge, baseGap int) int {
	if len(children) < 2 || len(edges) == 0 {
		return baseGap
	}
	owner := make(map[string]int, len(children)*2)
	for i, ch := range children {
		ids := make(map[string]bool)
		collectSubtreeIDs(ch, ids)
		for id := range ids {
			owner[id] = i
		}
	}
	gap := baseGap
	for _, e := range edges {
		oa, okA := owner[e.Source]
		ob, okB := owner[e.Target]
		if !okA || !okB || oa == ob {
			continue
		}
		if w := edgeDisplayWidth(e); w > 0 {
			needed := geometry.Snap(w + 30)
			if needed > gap {
				gap = min(190, needed)
			}
		}
	}
	return gap
}

func rowItemGapX(a, b *layoutNode, edges []ir.Edge, baseGap int) int {
	if a == nil || b == nil || len(edges) == 0 {
		return baseGap
	}
	aIDs := make(map[string]bool)
	bIDs := make(map[string]bool)
	collectSubtreeIDs(a, aIDs)
	collectSubtreeIDs(b, bIDs)

	aPad := 0
	if a.isBox {
		aPad = boxPadSide
	}
	bPad := 0
	if b.isBox {
		bPad = boxPadSide
	}

	gap := baseGap
	for _, e := range edges {
		connects := (aIDs[e.Source] && bIDs[e.Target]) || (bIDs[e.Source] && aIDs[e.Target])
		if !connects {
			continue
		}
		if w := edgeDisplayWidth(e); w > 0 {
			needed := geometry.Snap(w + 30 - aPad - bPad)
			if needed > gap {
				gap = min(190, needed)
			}
		}
	}
	return gap
}

func isContainerRole(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "container", "boundary", "zone", "vpc", "subnet", "cluster", "swimlane", "namespace":
		return true
	default:
		return false
	}
}

func collectUniqueProvenance(items []*layoutNode) []string {
	seen := map[string]bool{}
	var out []string
	var visit func(ln *layoutNode)
	visit = func(ln *layoutNode) {
		for _, p := range ln.irNode.Provenance {
			if p != "" && !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
		for _, ch := range ln.children {
			visit(ch)
		}
	}
	for _, it := range items {
		visit(it)
	}
	slices.Sort(out)
	return out
}

func computeSubtreeSizes(ln *layoutNode, edges []ir.Edge) {
	if !ln.isBox || len(ln.children) == 0 {
		w, h := measureNodeSlot(ln)
		if ln.isBox {
			w = 220
			h = 120
		}
		ln.rect = geometry.Rect{X: 0, Y: 0, W: w, H: h}
		return
	}

	for _, ch := range ln.children {
		computeSubtreeSizes(ch, edges)
	}

	cols := int(math.Ceil(math.Sqrt(float64(len(ln.children)))))
	if cols > 3 {
		cols = 3
	}
	if cols < 1 {
		cols = 1
	}

	colGap := containerColGapX(ln.children, edges, leafGapX)

	// Compute column widths and row heights.
	numRows := (len(ln.children) + cols - 1) / cols
	colWidths := make([]int, cols)
	rowHeights := make([]int, numRows)

	for i, ch := range ln.children {
		r := i / cols
		c := i % cols
		if ch.rect.W > colWidths[c] {
			colWidths[c] = ch.rect.W
		}
		if ch.rect.H > rowHeights[r] {
			rowHeights[r] = ch.rect.H
		}
	}

	curY := boxPadTop
	maxRight := boxPadSide
	for r := 0; r < numRows; r++ {
		curX := boxPadSide
		for c := 0; c < cols; c++ {
			idx := r*cols + c
			if idx >= len(ln.children) {
				break
			}
			ch := ln.children[idx]
			translateSubtree(ch, curX-ch.rect.X, curY-ch.rect.Y)
			if ch.rect.Right() > maxRight {
				maxRight = ch.rect.Right()
			}
			curX += colWidths[c] + colGap
		}
		curY += rowHeights[r] + leafGapY
	}

	totalH := curY - leafGapY + boxPadBottom
	totalW := maxRight + boxPadSide
	ln.rect = geometry.Rect{
		X: 0,
		Y: 0,
		W: geometry.Snap(totalW),
		H: geometry.Snap(totalH),
	}
}

func translateSubtree(ln *layoutNode, dx, dy int) {
	ln.rect.X += dx
	ln.rect.Y += dy
	for _, ch := range ln.children {
		translateSubtree(ch, dx, dy)
	}
}

func flattenSubtree(ln *layoutNode, parentID string, sv *geometry.SolvedView) {
	p := parentID
	if ln.irNode.Parent != "" {
		p = ln.irNode.Parent
	}
	if ln.isBox {
		iconID := ln.irNode.Icon
		if ln.iconSpec != nil && ln.iconSpec.DrawioGroupStyle != "" {
			iconID = ln.iconSpec.ID
		}
		sv.Containers = append(sv.Containers, geometry.ContainerBox{
			ID:          ln.irNode.ID,
			Label:       ln.irNode.Label,
			Sublabel:    ln.irNode.Sublabel,
			Plane:       ln.irNode.Plane,
			Role:        ln.irNode.Role,
			Icon:        iconID,
			NetworkZone: ln.irNode.NetworkZone,
			Provenance:  slices.Clone(ln.irNode.Provenance),
			Parent:      p,
			Rect:        ln.rect,
			Metadata:    ln.irNode.Metadata,
		})
		for _, ch := range ln.children {
			flattenSubtree(ch, ln.irNode.ID, sv)
		}
		return
	}

	if ln.iconSpec != nil {
		iconX := ln.rect.X + (ln.rect.W-iconBoxSize)/2
		iconRect := geometry.Rect{
			X: iconX,
			Y: ln.rect.Y,
			W: iconBoxSize,
			H: iconBoxSize,
		}
		lblRect := geometry.Rect{
			X: ln.rect.X,
			Y: ln.rect.Y + iconBoxSize,
			W: ln.rect.W,
			H: ln.rect.H - iconBoxSize,
		}
		sv.Nodes = append(sv.Nodes, geometry.PositionedNode{
			ID:          ln.irNode.ID,
			Label:       ln.irNode.Label,
			Sublabel:    ln.irNode.Sublabel,
			Plane:       ln.irNode.Plane,
			Role:        ln.irNode.Role,
			Icon:        ln.iconSpec.ID,
			NetworkZone: ln.irNode.NetworkZone,
			Provenance:  slices.Clone(ln.irNode.Provenance),
			Parent:      p,
			Rect:        iconRect,
			LabelRect:   &lblRect,
			Metadata:    ln.irNode.Metadata,
		})
		return
	}

	sv.Nodes = append(sv.Nodes, geometry.PositionedNode{
		ID:          ln.irNode.ID,
		Label:       ln.irNode.Label,
		Sublabel:    ln.irNode.Sublabel,
		Plane:       ln.irNode.Plane,
		Role:        ln.irNode.Role,
		Icon:        ln.irNode.Icon,
		NetworkZone: ln.irNode.NetworkZone,
		Provenance:  slices.Clone(ln.irNode.Provenance),
		Parent:      p,
		Rect:        ln.rect,
		Metadata:    ln.irNode.Metadata,
	})
}

func errNoSolver(t string) error {
	return fmt.Errorf("no solver for %q", t)
}
