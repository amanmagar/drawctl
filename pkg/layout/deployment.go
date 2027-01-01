package layout

import (
	"math"
	"slices"
	"strings"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
)

const (
	depMarginX    = 40
	depMarginY    = 40
	depTierGapY   = 100
	depRowGapY    = 80
	depColGapX    = 80
	depBoxPadTop  = 50
	depBoxPadSide = 30
	depBoxPadBot  = 30
	depMaxCols    = 4
)

type deploymentSolver struct{}

func init() {
	Register(ir.ViewDeployment, deploymentSolver{})
}

func (deploymentSolver) Solve(view ir.View, _ Options) (*geometry.SolvedView, error) {
	sv := &geometry.SolvedView{
		Type:  ir.ViewDeployment,
		Title: view.Title,
	}
	if sv.Title == "" {
		sv.Title = "Deployment Topology"
	}
	if len(view.Nodes) == 0 {
		return sv, nil
	}

	hasChild := make(map[string]bool, len(view.Nodes))
	for _, n := range view.Nodes {
		if n.Parent != "" {
			hasChild[n.Parent] = true
		}
	}

	nodeMap := make(map[string]*layoutNode, len(view.Nodes))
	ordered := make([]*layoutNode, 0, len(view.Nodes))
	for _, n := range view.Nodes {
		isBox := hasChild[n.ID] || isDeploymentZoneRole(n.Role)
		ln := newLayoutNode(n, isBox)
		nodeMap[n.ID] = ln
		ordered = append(ordered, ln)
	}

	var rawTopLevel []*layoutNode
	rootOf := make(map[string]string, len(view.Nodes))
	for _, ln := range ordered {
		if ln.irNode.Parent != "" {
			if p, ok := nodeMap[ln.irNode.Parent]; ok {
				p.children = append(p.children, ln)
				continue
			}
		}
		rawTopLevel = append(rawTopLevel, ln)
	}

	// Group unparented internal leaf nodes that share a NetworkZone into synthesized
	// zone containers so network boundaries remain explicit even without Parent links.
	zoneBuckets := make(map[string][]*layoutNode)
	var zoneOrder []string
	var topLevel []*layoutNode

	for _, ln := range rawTopLevel {
		zone := strings.TrimSpace(ln.irNode.NetworkZone)
		if !ln.isBox && zone != "" && ln.irNode.Plane != ir.PlaneExternal {
			key := strings.ToLower(zone)
			if _, exists := zoneBuckets[key]; !exists {
				zoneOrder = append(zoneOrder, key)
			}
			zoneBuckets[key] = append(zoneBuckets[key], ln)
			continue
		}
		topLevel = append(topLevel, ln)
	}

	for _, key := range zoneOrder {
		items := zoneBuckets[key]
		rawZone := strings.TrimSpace(items[0].irNode.NetworkZone)
		zoneID := uniqueSynthID(nodeMap, "zone_"+sanitizeSlug(rawZone))
		zoneBox := &layoutNode{
			irNode: ir.Node{
				ID:          zoneID,
				Label:       formatZoneTitle(rawZone),
				Role:        "zone",
				Plane:       dominantPlane(items, ir.PlaneData),
				NetworkZone: rawZone,
				Provenance:  collectUniqueProvenance(items),
			},
			isBox:    true,
			children: items,
		}
		nodeMap[zoneID] = zoneBox
		topLevel = append(topLevel, zoneBox)
	}

	for _, root := range topLevel {
		markSubtreeRoot(root, root.irNode.ID, rootOf)
	}

	// Classify top-level external roots by edge direction (callers top vs dependencies bottom).
	internalRoots := make(map[string]bool, len(topLevel))
	for _, root := range topLevel {
		if !isDeploymentExternalRoot(root) {
			internalRoots[root.irNode.ID] = true
		}
	}

	inFromInternal := make(map[string]int, len(topLevel))
	outToInternal := make(map[string]int, len(topLevel))
	for _, e := range view.Edges {
		srcRoot := rootOf[e.Source]
		dstRoot := rootOf[e.Target]
		if srcRoot == "" || dstRoot == "" || srcRoot == dstRoot {
			continue
		}
		if internalRoots[srcRoot] && !internalRoots[dstRoot] {
			inFromInternal[dstRoot]++
		}
		if !internalRoots[srcRoot] && internalRoots[dstRoot] {
			outToInternal[srcRoot]++
		}
	}

	var topExternal []*layoutNode
	var infraItems []*layoutNode
	var bottomDeps []*layoutNode

	for _, root := range topLevel {
		if internalRoots[root.irNode.ID] {
			// Standalone unparented State/Observability leaves without NetworkZone sit
			// cleanly in the bottom dependency band unless they are containers.
			if !root.isBox && (root.irNode.Plane == ir.PlaneState || root.irNode.Plane == ir.PlaneObservability) {
				bottomDeps = append(bottomDeps, root)
			} else {
				infraItems = append(infraItems, root)
			}
			continue
		}
		if classifyExternalBand(root, outToInternal[root.irNode.ID], inFromInternal[root.irNode.ID]) == 3 {
			bottomDeps = append(bottomDeps, root)
		} else {
			topExternal = append(topExternal, root)
		}
	}

	for _, root := range topExternal {
		computeDeploymentSubtree(root, view.Edges)
	}
	for _, root := range infraItems {
		computeDeploymentSubtree(root, view.Edges)
	}
	for _, root := range bottomDeps {
		computeDeploymentSubtree(root, view.Edges)
	}

	// Arrange top-level bands vertically, with infraItems ordered by zone/plane tier.
	var rows [][]*layoutNode
	if len(topExternal) > 0 {
		extRows, _, _ := arrangeGridBlock(topExternal, min(len(topExternal), depMaxCols), depColGapX, depRowGapY)
		rows = append(rows, extRows...)
	}
	if len(infraItems) > 0 {
		slices.SortStableFunc(infraItems, func(a, b *layoutNode) int {
			ta, tb := deploymentTier(a), deploymentTier(b)
			if ta != tb {
				return ta - tb
			}
			// Keep larger containers together nicely after ingress/edge standalone items.
			if a.isBox != b.isBox {
				if a.isBox {
					return 1
				}
				return -1
			}
			return 0
		})
		infraRows := buildTieredDeploymentRows(infraItems, depMaxCols, depColGapX)
		rows = append(rows, infraRows...)
	}
	if len(bottomDeps) > 0 {
		depRows, _, _ := arrangeGridBlock(bottomDeps, min(len(bottomDeps), depMaxCols), depColGapX, depRowGapY)
		rows = append(rows, depRows...)
	}

	rowMetrics := make([]struct{ w, h int }, len(rows))
	maxRowW := 0
	for rIdx, row := range rows {
		w := 0
		h := 0
		for i, item := range row {
			if i > 0 {
				w += depColGapX
			}
			w += item.rect.W
			if item.rect.H > h {
				h = item.rect.H
			}
		}
		rowMetrics[rIdx].w = w
		rowMetrics[rIdx].h = h
		if w > maxRowW {
			maxRowW = w
		}
	}

	curY := depMarginY
	maxRight := depMarginX
	maxBottom := depMarginY

	for rIdx, row := range rows {
		rm := rowMetrics[rIdx]
		startX := depMarginX + geometry.Snap((maxRowW-rm.w)/2)
		if startX < depMarginX {
			startX = depMarginX
		}
		curX := startX
		for _, item := range row {
			itemY := curY + geometry.Snap((rm.h-item.rect.H)/2)
			translateSubtree(item, curX-item.rect.X, itemY-item.rect.Y)
			if item.rect.Right() > maxRight {
				maxRight = item.rect.Right()
			}
			if item.rect.Bottom() > maxBottom {
				maxBottom = item.rect.Bottom()
			}
			curX += item.rect.W + depColGapX
		}
		curY += rm.h + depTierGapY
	}

	for _, row := range rows {
		for _, item := range row {
			flattenSubtree(item, "", sv)
		}
	}

	sv.Edges = RouteOrthogonalCorridorsWithParents(view.Edges, sv.Nodes, sv.Containers)

	maxEdgeY := maxBottom
	for _, e := range sv.Edges {
		for _, wp := range e.Waypoints {
			if wp.X+depMarginX > maxRight {
				maxRight = geometry.Snap(wp.X + depMarginX)
			}
			if wp.Y > maxEdgeY {
				maxEdgeY = wp.Y
			}
			if wp.Y+depMarginY > maxBottom {
				maxBottom = geometry.Snap(wp.Y + depMarginY)
			}
		}
	}

	legendItems := BuildLegendItems(view.Nodes)
	if len(legendItems) >= 3 {
		sv.Legend = legendItems
		legendCols := min(len(legendItems), 4)
		legendRows := (len(legendItems) + legendCols - 1) / legendCols
		legendW := geometry.Snap(max(320, legendCols*140+40))
		legendH := geometry.Snap(30 + legendRows*30 + 10)
		legendRect := geometry.Rect{
			X: depMarginX,
			Y: geometry.Snap(max(maxBottom, maxEdgeY) + 50),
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

	sv.Width = geometry.Snap(maxRight + depMarginX)
	sv.Height = geometry.Snap(maxBottom + depMarginY)
	return sv, nil
}

func isDeploymentZoneRole(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "cloud", "region", "az", "availability_zone", "vpc", "subnet", "cluster",
		"namespace", "zone", "boundary", "swimlane", "network", "environment", "account":
		return true
	default:
		return false
	}
}

func isDeploymentExternalRoot(ln *layoutNode) bool {
	role := strings.ToLower(strings.TrimSpace(ln.irNode.Role))
	return ln.irNode.Plane == ir.PlaneExternal || role == "external" || role == "client" || role == "user" || role == "actor"
}

func deploymentLeafSize(n ir.Node) (int, int) {
	return measureLeafNode(n)
}

func computeDeploymentSubtree(ln *layoutNode, edges []ir.Edge) {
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
		computeDeploymentSubtree(ch, edges)
	}

	colGap := containerColGapX(ln.children, edges, depColGapX)
	rows := buildTieredDeploymentRows(ln.children, 3, colGap)

	maxRowW := 0
	totalContentH := 0
	rowMetrics := make([]struct{ w, h int }, len(rows))
	for rIdx, row := range rows {
		w := 0
		h := 0
		for i, ch := range row {
			if i > 0 {
				w += colGap
			}
			w += ch.rect.W
			if ch.rect.H > h {
				h = ch.rect.H
			}
		}
		rowMetrics[rIdx].w = w
		rowMetrics[rIdx].h = h
		if w > maxRowW {
			maxRowW = w
		}
		if rIdx > 0 {
			totalContentH += depRowGapY
		}
		totalContentH += h
	}

	if maxRowW < 180 {
		maxRowW = 180
	}

	curY := depBoxPadTop
	for rIdx, row := range rows {
		rm := rowMetrics[rIdx]
		curX := depBoxPadSide + geometry.Snap((maxRowW-rm.w)/2)
		for _, ch := range row {
			chY := curY + geometry.Snap((rm.h-ch.rect.H)/2)
			translateSubtree(ch, curX-ch.rect.X, chY-ch.rect.Y)
			curX += ch.rect.W + colGap
		}
		curY += rm.h + depRowGapY
	}

	ln.rect = geometry.Rect{
		X: 0,
		Y: 0,
		W: geometry.Snap(maxRowW + 2*depBoxPadSide),
		H: geometry.Snap(depBoxPadTop + totalContentH + depBoxPadBot),
	}
}

func buildTieredDeploymentRows(items []*layoutNode, maxCols, colGap int) [][]*layoutNode {
	if len(items) == 0 {
		return nil
	}

	buckets := make(map[int][]*layoutNode)
	var tiers []int
	for _, it := range items {
		t := deploymentTier(it)
		if _, ok := buckets[t]; !ok {
			tiers = append(tiers, t)
		}
		buckets[t] = append(buckets[t], it)
	}
	slices.Sort(tiers)

	// If all items fall into a single tier, use a balanced grid.
	if len(tiers) == 1 {
		cols := int(math.Ceil(math.Sqrt(float64(len(items)))))
		cols = max(1, min(cols, maxCols))
		rows, _, _ := arrangeGridBlock(items, cols, colGap, depRowGapY)
		return rows
	}

	var rows [][]*layoutNode
	for _, t := range tiers {
		group := buckets[t]
		cols := min(len(group), maxCols)
		subRows, _, _ := arrangeGridBlock(group, cols, colGap, depRowGapY)
		rows = append(rows, subRows...)
	}
	return rows
}

func deploymentTier(ln *layoutNode) int {
	zone := strings.ToLower(strings.TrimSpace(ln.irNode.NetworkZone))
	switch {
	case strings.Contains(zone, "external") || strings.Contains(zone, "internet"):
		return 0
	case strings.Contains(zone, "public") || strings.Contains(zone, "dmz") ||
		strings.Contains(zone, "ingress") || strings.Contains(zone, "edge"):
		return 1
	case strings.Contains(zone, "data") || strings.Contains(zone, "isolated") ||
		strings.Contains(zone, "db") || strings.Contains(zone, "state") ||
		strings.Contains(zone, "restricted"):
		return 3
	case strings.Contains(zone, "private") || strings.Contains(zone, "app") ||
		strings.Contains(zone, "compute") || strings.Contains(zone, "control"):
		return 2
	}

	switch ln.irNode.Plane {
	case ir.PlaneExternal:
		return 0
	case ir.PlaneEdge:
		return 1
	case ir.PlaneControl, ir.PlaneData:
		return 2
	case ir.PlaneState, ir.PlaneObservability:
		return 3
	default:
		return 2
	}
}

func sanitizeSlug(s string) string {
	var b strings.Builder
	lastUnderscore := false
	for _, r := range strings.ToLower(s) {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAlnum {
			b.WriteRune(r)
			lastUnderscore = false
			continue
		}
		if !lastUnderscore && b.Len() > 0 {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "network"
	}
	if out[0] >= '0' && out[0] <= '9' {
		return "z_" + out
	}
	return out
}

func formatZoneTitle(zone string) string {
	trimmed := strings.TrimSpace(zone)
	if trimmed == "" {
		return "Network Zone"
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "zone") || strings.Contains(lower, "subnet") || strings.Contains(lower, "vpc") {
		return trimmed
	}
	return strings.ToUpper(trimmed[:1]) + trimmed[1:] + " Zone"
}
