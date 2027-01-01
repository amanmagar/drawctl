package layout

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
)

const (
	contextMarginX    = 40
	contextMarginY    = 40
	contextBandGapY   = 100
	contextRowGapY    = 70
	contextColGapX    = 80
	contextBoxPadTop  = 50
	contextBoxPadSide = 30
	contextBoxPadBot  = 30
	contextMaxCols    = 4
)

type contextSolver struct{}

func init() {
	Register(ir.ViewContext, contextSolver{})
}

func (contextSolver) Solve(view ir.View, _ Options) (*geometry.SolvedView, error) {
	sv := &geometry.SolvedView{
		Type:  ir.ViewContext,
		Title: view.Title,
	}
	if sv.Title == "" {
		sv.Title = "System Context"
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
		isBox := hasChild[n.ID] || isContainerRole(n.Role)
		ln := newLayoutNode(n, isBox)
		nodeMap[n.ID] = ln
		ordered = append(ordered, ln)
	}

	var topLevel []*layoutNode
	rootOf := make(map[string]string, len(view.Nodes))
	for _, ln := range ordered {
		if ln.irNode.Parent != "" {
			if p, ok := nodeMap[ln.irNode.Parent]; ok {
				p.children = append(p.children, ln)
				continue
			}
		}
		topLevel = append(topLevel, ln)
	}

	// Map every node ID to its top-level subtree root ID for edge-direction classification.
	for _, root := range topLevel {
		markSubtreeRoot(root, root.irNode.ID, rootOf)
	}

	// Partition top-level items into:
	//   - callers (Band 1)
	//   - system (Band 2: internal system nodes enclosed in Trust Boundary)
	//   - dependencies (Band 3: external dependencies / origins / state)
	var callerItems []*layoutNode
	var systemItems []*layoutNode
	var depItems []*layoutNode

	// First identify internal system roots so edge directions from/to external roots are clear.
	internalRoots := make(map[string]bool, len(topLevel))
	for _, root := range topLevel {
		if isContextSystemRoot(root) {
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

	for _, root := range topLevel {
		if internalRoots[root.irNode.ID] {
			systemItems = append(systemItems, root)
			continue
		}
		if classifyExternalBand(root, outToInternal[root.irNode.ID], inFromInternal[root.irNode.ID]) == 3 {
			depItems = append(depItems, root)
		} else {
			callerItems = append(callerItems, root)
		}
	}

	// Wrap Band 2 system nodes inside a Target System Trust Boundary container unless
	// there is already a single explicit top-level container enclosing all system nodes.
	var trustBoundary *layoutNode
	if len(systemItems) == 1 && systemItems[0].isBox {
		trustBoundary = systemItems[0]
		layoutContextBoundary(trustBoundary, view.Edges)
	} else if len(systemItems) > 0 {
		boundaryID := uniqueSynthID(nodeMap, "trust_boundary")
		boundaryPlane := dominantPlane(systemItems, ir.PlaneControl)
		trustBoundary = &layoutNode{
			irNode: ir.Node{
				ID:         boundaryID,
				Label:      "Target System",
				Sublabel:   "Trust Boundary",
				Role:       "boundary",
				Plane:      boundaryPlane,
				Provenance: collectUniqueProvenance(systemItems),
			},
			isBox:    true,
			children: systemItems,
		}
		layoutContextBoundary(trustBoundary, view.Edges)
	}

	// Measure Band 1 (Callers) and Band 3 (Dependencies) as multi-row bands.
	for _, it := range callerItems {
		computeContextSubtreeSizes(it, view.Edges)
	}
	for _, it := range depItems {
		computeContextSubtreeSizes(it, view.Edges)
	}

	type bandBlock struct {
		rows  [][]*layoutNode
		width int
		h     int
	}

	buildBand := func(items []*layoutNode) *bandBlock {
		if len(items) == 0 {
			return nil
		}
		cols := min(len(items), contextMaxCols)
		rows, w, h := arrangeGridBlock(items, cols, contextColGapX, contextRowGapY)
		return &bandBlock{rows: rows, width: w, h: h}
	}

	callerBand := buildBand(callerItems)
	var systemBand *bandBlock
	if trustBoundary != nil {
		systemBand = &bandBlock{
			rows:  [][]*layoutNode{{trustBoundary}},
			width: trustBoundary.rect.W,
			h:     trustBoundary.rect.H,
		}
	}
	depBand := buildBand(depItems)

	bands := make([]*bandBlock, 0, 3)
	maxBandW := 0
	for _, b := range []*bandBlock{callerBand, systemBand, depBand} {
		if b == nil {
			continue
		}
		bands = append(bands, b)
		if b.width > maxBandW {
			maxBandW = b.width
		}
	}

	curY := contextMarginY
	maxRight := contextMarginX
	maxBottom := contextMarginY

	for _, b := range bands {
		curRowY := curY
		for _, row := range b.rows {
			rowW := 0
			rowH := 0
			for i, item := range row {
				if i > 0 {
					rowW += contextColGapX
				}
				rowW += item.rect.W
				if item.rect.H > rowH {
					rowH = item.rect.H
				}
			}

			startX := contextMarginX + geometry.Snap((maxBandW-rowW)/2)
			if startX < contextMarginX {
				startX = contextMarginX
			}
			curX := startX
			for _, item := range row {
				// Vertically center items within the row on the 10px grid.
				itemY := curRowY + geometry.Snap((rowH-item.rect.H)/2)
				translateSubtree(item, curX-item.rect.X, itemY-item.rect.Y)
				if item.rect.Right() > maxRight {
					maxRight = item.rect.Right()
				}
				if item.rect.Bottom() > maxBottom {
					maxBottom = item.rect.Bottom()
				}
				curX += item.rect.W + contextColGapX
			}
			curRowY += rowH + contextRowGapY
		}
		curY += b.h + contextBandGapY
	}

	for _, b := range bands {
		for _, row := range b.rows {
			for _, item := range row {
				flattenSubtree(item, "", sv)
			}
		}
	}

	sv.Edges = RouteOrthogonalCorridorsWithParents(view.Edges, sv.Nodes, sv.Containers)

	maxEdgeY := maxBottom
	for _, e := range sv.Edges {
		for _, wp := range e.Waypoints {
			if wp.X+contextMarginX > maxRight {
				maxRight = geometry.Snap(wp.X + contextMarginX)
			}
			if wp.Y > maxEdgeY {
				maxEdgeY = wp.Y
			}
			if wp.Y+contextMarginY > maxBottom {
				maxBottom = geometry.Snap(wp.Y + contextMarginY)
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
			X: contextMarginX,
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

	sv.Width = geometry.Snap(maxRight + contextMarginX)
	sv.Height = geometry.Snap(maxBottom + contextMarginY)
	return sv, nil
}

func markSubtreeRoot(ln *layoutNode, rootID string, rootOf map[string]string) {
	rootOf[ln.irNode.ID] = rootID
	for _, ch := range ln.children {
		markSubtreeRoot(ch, rootID, rootOf)
	}
}

func isContextSystemRoot(ln *layoutNode) bool {
	role := strings.ToLower(strings.TrimSpace(ln.irNode.Role))
	if ln.irNode.Plane == ir.PlaneExternal || role == "external" || role == "client" || role == "user" || role == "actor" {
		return false
	}
	if ln.irNode.Plane == ir.PlaneState && !ln.isBox {
		return false
	}
	if ln.irNode.Plane == ir.PlaneState && ln.isBox {
		// Top-level state container without internal plane children acts as downstream dependency.
		hasNonState := false
		for _, ch := range ln.children {
			if ch.irNode.Plane != ir.PlaneState && ch.irNode.Plane != ir.PlaneExternal {
				hasNonState = true
				break
			}
		}
		return hasNonState
	}
	return true
}

func classifyExternalBand(ln *layoutNode, outToInternal, inFromInternal int) int {
	if ln.irNode.Plane == ir.PlaneState {
		return 3
	}
	role := strings.ToLower(strings.TrimSpace(ln.irNode.Role))
	switch role {
	case "database", "store", "cache", "origin", "dependency", "third_party", "third-party",
		"external_system", "idp", "kms", "secret_store", "sink", "broker":
		return 3
	case "client", "user", "actor", "caller", "browser", "cli", "consumer":
		return 1
	}
	if inFromInternal > 0 && outToInternal == 0 {
		return 3
	}
	if outToInternal > 0 && inFromInternal == 0 {
		return 1
	}
	if inFromInternal > outToInternal {
		return 3
	}
	return 1
}

func uniqueSynthID(existing map[string]*layoutNode, base string) string {
	if _, exists := existing[base]; !exists {
		return base
	}
	for i := 1; ; i++ {
		cand := fmt.Sprintf("%s_%d", base, i)
		if _, exists := existing[cand]; !exists {
			return cand
		}
	}
}

func dominantPlane(items []*layoutNode, fallback string) string {
	counts := make(map[string]int, len(items))
	best := fallback
	bestCount := 0
	for _, it := range items {
		p := it.irNode.Plane
		if p == "" {
			continue
		}
		counts[p]++
		if counts[p] > bestCount {
			bestCount = counts[p]
			best = p
		}
	}
	return best
}

func contextLeafSize(n ir.Node) (int, int) {
	return measureLeafNode(n)
}

func computeContextSubtreeSizes(ln *layoutNode, edges []ir.Edge) {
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
		computeContextSubtreeSizes(ch, edges)
	}

	cols := int(math.Ceil(math.Sqrt(float64(len(ln.children)))))
	cols = max(1, min(cols, 3))
	colGap := containerColGapX(ln.children, edges, contextColGapX)
	rows, contentW, contentH := arrangeGridBlock(ln.children, cols, colGap, contextRowGapY)

	curY := contextBoxPadTop
	for _, row := range rows {
		rowW := 0
		rowH := 0
		for i, ch := range row {
			if i > 0 {
				rowW += colGap
			}
			rowW += ch.rect.W
			if ch.rect.H > rowH {
				rowH = ch.rect.H
			}
		}
		curX := contextBoxPadSide + geometry.Snap((contentW-rowW)/2)
		for _, ch := range row {
			chY := curY + geometry.Snap((rowH-ch.rect.H)/2)
			translateSubtree(ch, curX-ch.rect.X, chY-ch.rect.Y)
			curX += ch.rect.W + colGap
		}
		curY += rowH + contextRowGapY
	}

	ln.rect = geometry.Rect{
		X: 0,
		Y: 0,
		W: geometry.Snap(contentW + 2*contextBoxPadSide),
		H: geometry.Snap(contextBoxPadTop + contentH + contextBoxPadBot),
	}
}

func layoutContextBoundary(boundary *layoutNode, edges []ir.Edge) {
	if len(boundary.children) == 0 {
		boundary.rect = geometry.Rect{X: 0, Y: 0, W: 260, H: 140}
		return
	}

	for _, ch := range boundary.children {
		computeContextSubtreeSizes(ch, edges)
	}

	colGap := containerColGapX(boundary.children, edges, contextColGapX)

	// Group internal system children into layered sub-rows by architectural plane:
	//   Tier 0: edge
	//   Tier 1: control & data
	//   Tier 2: state & observability
	tierBuckets := make([][]*layoutNode, 3)
	for _, ch := range boundary.children {
		switch ch.irNode.Plane {
		case ir.PlaneEdge:
			tierBuckets[0] = append(tierBuckets[0], ch)
		case ir.PlaneState, ir.PlaneObservability:
			tierBuckets[2] = append(tierBuckets[2], ch)
		default:
			tierBuckets[1] = append(tierBuckets[1], ch)
		}
	}

	var rows [][]*layoutNode
	nonEmptyBuckets := 0
	for _, b := range tierBuckets {
		if len(b) > 0 {
			nonEmptyBuckets++
		}
	}

	if nonEmptyBuckets <= 1 {
		cols := int(math.Ceil(math.Sqrt(float64(len(boundary.children)))))
		cols = max(1, min(cols, 3))
		rows, _, _ = arrangeGridBlock(boundary.children, cols, colGap, contextRowGapY)
	} else {
		for _, bucket := range tierBuckets {
			if len(bucket) == 0 {
				continue
			}
			// Keep control nodes ahead of data nodes in the middle tier for left-to-right clarity.
			slices.SortStableFunc(bucket, func(a, b *layoutNode) int {
				return planeOrderRank(a.irNode.Plane) - planeOrderRank(b.irNode.Plane)
			})
			cols := min(len(bucket), 3)
			subRows, _, _ := arrangeGridBlock(bucket, cols, colGap, contextRowGapY)
			rows = append(rows, subRows...)
		}
	}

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
			totalContentH += contextRowGapY
		}
		totalContentH += h
	}

	// Ensure Trust Boundary header label has comfortable minimum width.
	if maxRowW < 200 {
		maxRowW = 200
	}

	curY := contextBoxPadTop
	for rIdx, row := range rows {
		rm := rowMetrics[rIdx]
		curX := contextBoxPadSide + geometry.Snap((maxRowW-rm.w)/2)
		for _, ch := range row {
			chY := curY + geometry.Snap((rm.h-ch.rect.H)/2)
			translateSubtree(ch, curX-ch.rect.X, chY-ch.rect.Y)
			curX += ch.rect.W + colGap
		}
		curY += rm.h + contextRowGapY
	}

	boundary.rect = geometry.Rect{
		X: 0,
		Y: 0,
		W: geometry.Snap(maxRowW + 2*contextBoxPadSide),
		H: geometry.Snap(contextBoxPadTop + totalContentH + contextBoxPadBot),
	}
}

func planeOrderRank(plane string) int {
	switch plane {
	case ir.PlaneExternal:
		return 0
	case ir.PlaneEdge:
		return 1
	case ir.PlaneControl:
		return 2
	case ir.PlaneData:
		return 3
	case ir.PlaneState:
		return 4
	case ir.PlaneObservability:
		return 5
	default:
		return 6
	}
}

func arrangeGridBlock(items []*layoutNode, cols, gapX, gapY int) ([][]*layoutNode, int, int) {
	if len(items) == 0 {
		return nil, 0, 0
	}
	if cols < 1 {
		cols = 1
	}
	numRows := (len(items) + cols - 1) / cols
	rows := make([][]*layoutNode, 0, numRows)
	maxW := 0
	totalH := 0

	for r := 0; r < numRows; r++ {
		start := r * cols
		end := min(start+cols, len(items))
		row := items[start:end]
		rows = append(rows, row)

		rowW := 0
		rowH := 0
		for i, it := range row {
			if i > 0 {
				rowW += gapX
			}
			rowW += it.rect.W
			if it.rect.H > rowH {
				rowH = it.rect.H
			}
		}
		if rowW > maxW {
			maxW = rowW
		}
		if r > 0 {
			totalH += gapY
		}
		totalH += rowH
	}

	return rows, maxW, totalH
}
