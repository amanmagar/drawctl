package layout

import (
	"container/heap"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
)

// Side identifies which perimeter side of a box an edge attaches to.
type Side int

const (
	SideTop Side = iota
	SideRight
	SideBottom
	SideLeft
)

// PortAssignment records normalized perimeter port coordinates for an edge.
type PortAssignment struct {
	ExitX     float64
	ExitY     float64
	EntryX    float64
	EntryY    float64
	ExitSide  Side
	EntrySide Side
}

type portAttachment struct {
	edgeID     string
	isSource   bool
	otherCoord int
}

// DistributePorts assigns evenly spaced, grid-aligned perimeter ports on each
// box side so multiple edges sharing a side never stack on top of one another.
func DistributePorts(edges []ir.Edge, rects map[string]geometry.Rect) map[string]PortAssignment {
	return distributePortsWithLabels(edges, rects, nil)
}

// DistributePortsWithNodes assigns distributed perimeter ports while avoiding
// the bottom side of pure-icon nodes that have reserved LabelRects beneath them.
func DistributePortsWithNodes(edges []ir.Edge, nodes []geometry.PositionedNode, containers []geometry.ContainerBox) map[string]PortAssignment {
	rects := make(map[string]geometry.Rect, len(nodes)+len(containers))
	hasBottomLabel := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		rects[n.ID] = n.Rect
		if n.LabelRect != nil {
			hasBottomLabel[n.ID] = true
		}
	}
	for _, c := range containers {
		rects[c.ID] = c.Rect
	}
	return distributePortsWithLabels(edges, rects, hasBottomLabel)
}

func distributePortsWithLabels(edges []ir.Edge, rects map[string]geometry.Rect, hasBottomLabel map[string]bool) map[string]PortAssignment {
	assignments := make(map[string]PortAssignment, len(edges))
	sideGroups := make(map[nodeSideKey][]portAttachment)

	for _, e := range edges {
		srcRect, okSrc := rects[e.Source]
		dstRect, okDst := rects[e.Target]
		if !okSrc || !okDst {
			assignments[e.ID] = PortAssignment{
				ExitX: 0.5, ExitY: 1.0,
				EntryX: 0.5, EntryY: 0.0,
				ExitSide: SideBottom, EntrySide: SideTop,
			}
			continue
		}

		exitSide, entrySide := chooseSidesForNodes(e.Source == e.Target, srcRect, dstRect, hasBottomLabel[e.Source], hasBottomLabel[e.Target])
		assignments[e.ID] = PortAssignment{
			ExitSide:  exitSide,
			EntrySide: entrySide,
		}

		srcCenter := srcRect.Center()
		dstCenter := dstRect.Center()

		sideGroups[nodeSideKey{nodeID: e.Source, side: exitSide}] = append(
			sideGroups[nodeSideKey{nodeID: e.Source, side: exitSide}],
			portAttachment{
				edgeID:     e.ID,
				isSource:   true,
				otherCoord: perpCoord(exitSide, dstCenter),
			},
		)
		sideGroups[nodeSideKey{nodeID: e.Target, side: entrySide}] = append(
			sideGroups[nodeSideKey{nodeID: e.Target, side: entrySide}],
			portAttachment{
				edgeID:     e.ID,
				isSource:   false,
				otherCoord: perpCoord(entrySide, srcCenter),
			},
		)
	}

	for key, group := range sideGroups {
		rect := rects[key.nodeID]
		sort.SliceStable(group, func(i, j int) bool {
			if group[i].otherCoord != group[j].otherCoord {
				return group[i].otherCoord < group[j].otherCoord
			}
			return group[i].edgeID < group[j].edgeID
		})

		n := len(group)
		for idx, att := range group {
			px, py := distributedPortCoords(rect, key.side, idx, n)
			pa := assignments[att.edgeID]
			if att.isSource {
				pa.ExitX = px
				pa.ExitY = py
			} else {
				pa.EntryX = px
				pa.EntryY = py
			}
			assignments[att.edgeID] = pa
		}
	}

	return assignments
}

type nodeSideKey struct {
	nodeID string
	side   Side
}

func chooseSides(selfCall bool, src, dst geometry.Rect) (Side, Side) {
	return chooseSidesForNodes(selfCall, src, dst, false, false)
}

func chooseSidesForNodes(selfCall bool, src, dst geometry.Rect, srcHasBottomLabel, dstHasBottomLabel bool) (Side, Side) {
	if selfCall {
		if srcHasBottomLabel {
			return SideRight, SideTop
		}
		return SideRight, SideBottom
	}

	vGapDown := dst.Y - src.Bottom()
	vGapUp := src.Y - dst.Bottom()
	hGapRight := dst.X - src.Right()
	hGapLeft := src.X - dst.Right()

	if vGapDown >= 20 {
		if srcHasBottomLabel {
			if dst.Center().X < src.Center().X {
				return SideLeft, SideTop
			}
			return SideRight, SideTop
		}
		return SideBottom, SideTop
	}
	if vGapUp >= 20 {
		if dstHasBottomLabel {
			if src.Center().X < dst.Center().X {
				return SideTop, SideLeft
			}
			return SideTop, SideRight
		}
		return SideTop, SideBottom
	}
	if hGapRight >= 20 {
		return SideRight, SideLeft
	}
	if hGapLeft >= 20 {
		return SideLeft, SideRight
	}

	sc := src.Center()
	dc := dst.Center()
	dx := dc.X - sc.X
	dy := dc.Y - sc.Y

	if absInt(dy) >= absInt(dx) {
		if dy >= 0 {
			if srcHasBottomLabel {
				if dx < 0 {
					return SideLeft, SideTop
				}
				return SideRight, SideTop
			}
			return SideBottom, SideTop
		}
		if dstHasBottomLabel {
			if dx > 0 {
				return SideTop, SideLeft
			}
			return SideTop, SideRight
		}
		return SideTop, SideBottom
	}
	if dx >= 0 {
		return SideRight, SideLeft
	}
	return SideLeft, SideRight
}

func isVerticalSide(s Side) bool {
	return s == SideTop || s == SideBottom
}

func oppositeSide(s Side) Side {
	switch s {
	case SideTop:
		return SideBottom
	case SideBottom:
		return SideTop
	case SideLeft:
		return SideRight
	case SideRight:
		return SideLeft
	default:
		return s
	}
}

func stubPoint(p geometry.Point, s Side, dist int) geometry.Point {
	switch s {
	case SideTop:
		return geometry.Point{X: p.X, Y: p.Y - dist}
	case SideBottom:
		return geometry.Point{X: p.X, Y: p.Y + dist}
	case SideLeft:
		return geometry.Point{X: p.X - dist, Y: p.Y}
	case SideRight:
		return geometry.Point{X: p.X + dist, Y: p.Y}
	default:
		return p
	}
}

func chooseStubLen(pStart, pEnd geometry.Point, exitSide, entrySide Side) int {
	if exitSide == oppositeSide(entrySide) {
		var gap int
		switch exitSide {
		case SideBottom:
			gap = pEnd.Y - pStart.Y
		case SideTop:
			gap = pStart.Y - pEnd.Y
		case SideRight:
			gap = pEnd.X - pStart.X
		case SideLeft:
			gap = pStart.X - pEnd.X
		}
		if gap < 20 {
			return 0
		}
		if gap < 40 {
			return 10
		}
	}
	return 20
}

func inflateRect(r geometry.Rect, pad int) geometry.Rect {
	return geometry.Rect{
		X: r.X - pad,
		Y: r.Y - pad,
		W: r.W + 2*pad,
		H: r.H + 2*pad,
	}
}

func pointStrictlyInsideRect(p geometry.Point, r geometry.Rect) bool {
	return p.X > r.X && p.X < r.Right() && p.Y > r.Y && p.Y < r.Bottom()
}

func perpCoord(side Side, p geometry.Point) int {
	if side == SideTop || side == SideBottom {
		return p.X
	}
	return p.Y
}

func distributedPortCoords(r geometry.Rect, side Side, idx, total int) (float64, float64) {
	span := r.H
	if side == SideTop || side == SideBottom {
		span = r.W
	}

	var offset int
	if total <= 1 || span < 40 {
		offset = geometry.Snap(span / 2)
	} else if span == 60 && total == 2 {
		if idx == 0 {
			offset = 20
		} else {
			offset = 40
		}
	} else {
		margin := 20
		if span < 80 {
			margin = 10
		}
		usable := span - 2*margin
		if usable <= 0 {
			offset = geometry.Snap(span / 2)
		} else {
			pos := float64(margin) + (float64(idx)*float64(usable))/float64(total-1)
			offset = geometry.Snap(int(math.Round(pos)))
		}
	}
	if offset < 10 && span >= 20 {
		offset = 10
	}
	if offset > span-10 && span >= 20 {
		offset = span - 10
	}

	frac := roundFrac(float64(offset) / float64(span))
	switch side {
	case SideTop:
		return frac, 0.0
	case SideBottom:
		return frac, 1.0
	case SideLeft:
		return 0.0, frac
	case SideRight:
		return 1.0, frac
	default:
		return 0.5, 0.5
	}
}

func roundFrac(v float64) float64 {
	return math.Round(v*1000) / 1000
}

// RouteOrthogonalCorridors routes edges orthogonally between rects along snapped
// corridors while avoiding intersections with unrelated nodes and non-ancestor containers.
func RouteOrthogonalCorridors(
	edges []ir.Edge,
	rects map[string]geometry.Rect,
	containers []geometry.ContainerBox,
) []geometry.RoutedEdge {
	ports := DistributePorts(edges, rects)
	containerMap := make(map[string]geometry.ContainerBox, len(containers))
	for _, c := range containers {
		containerMap[c.ID] = c
	}

	// Build leaf/node obstacle map (exclude containers since container ancestry is per-edge).
	nodeObstacles := make(map[string]geometry.Rect)
	for id, r := range rects {
		if _, isContainer := containerMap[id]; !isContainer {
			nodeObstacles[id] = r
		}
	}

	// Map each node/container ID to its parent for ancestry checks.
	parentMap := make(map[string]string, len(containers))
	for _, c := range containers {
		if c.Parent != "" {
			parentMap[c.ID] = c.Parent
		}
	}

	allNodeRects := make([]geometry.Rect, 0, len(nodeObstacles))
	for _, r := range nodeObstacles {
		allNodeRects = append(allNodeRects, r)
	}
	placedLabels := make([]geometry.Rect, 0, len(edges))

	routed := make([]geometry.RoutedEdge, 0, len(edges))
	usedSegments := make([]segmentPair, 0, len(edges)*4)

	for _, e := range edges {
		pa := ports[e.ID]
		re := geometry.RoutedEdge{
			ID:       e.ID,
			Source:   e.Source,
			Target:   e.Target,
			Label:    e.Label,
			Protocol: e.Protocol,
			Kind:     e.Kind,
			Dashed:   e.Kind == ir.KindAsync || e.Kind == ir.KindReturn || e.Kind == ir.KindObserve || e.Kind == ir.KindConfig,
			SelfCall: e.Source == e.Target,
			ExitX:    pa.ExitX,
			ExitY:    pa.ExitY,
			EntryX:   pa.EntryX,
			EntryY:   pa.EntryY,
		}

		srcRect, okSrc := rects[e.Source]
		dstRect, okDst := rects[e.Target]
		if !okSrc || !okDst {
			routed = append(routed, re)
			continue
		}

		pStart := srcRect.PortPoint(pa.ExitX, pa.ExitY)
		pEnd := dstRect.PortPoint(pa.EntryX, pa.EntryY)

		if re.SelfCall {
			wps := []geometry.Point{
				{X: pStart.X + 30, Y: pStart.Y},
				{X: pStart.X + 30, Y: pEnd.Y + 30},
				{X: pEnd.X, Y: pEnd.Y + 30},
			}
			re.Waypoints = wps
			re.LabelPos = &geometry.Point{X: pStart.X + 30, Y: geometry.Snap((pStart.Y + pEnd.Y + 30) / 2)}
			routed = append(routed, re)
			continue
		}

		obstacles := collectEdgeObstacles(e.Source, e.Target, rects, nodeObstacles, containers)
		poly := findOrthogonalPath(pStart, pEnd, srcRect, dstRect, pa.ExitSide, pa.EntrySide, obstacles, usedSegments)
		if len(poly) > 2 {
			re.Waypoints = poly[1 : len(poly)-1]
		}
		if lp, lr := computeSmartLabelPos(poly, formatRouterEdgeLabel(e.Label, e.Protocol), allNodeRects, containers, placedLabels); lp != nil {
			re.LabelPos = lp
			placedLabels = append(placedLabels, lr)
		}
		for i := 0; i < len(poly)-1; i++ {
			if poly[i] != poly[i+1] {
				usedSegments = append(usedSegments, segmentPair{a: poly[i], b: poly[i+1]})
			}
		}
		routed = append(routed, re)
	}

	return routed
}

// RouteOrthogonalCorridorsWithParents routes edges with explicit node->parent lookup
// so container ancestry is respected when checking non-ancestor container obstacles.
func RouteOrthogonalCorridorsWithParents(
	edges []ir.Edge,
	nodes []geometry.PositionedNode,
	containers []geometry.ContainerBox,
) []geometry.RoutedEdge {
	rects := make(map[string]geometry.Rect, len(nodes)+len(containers))
	nodeParents := make(map[string]string, len(nodes))
	hasBottomLabel := make(map[string]bool, len(nodes))
	allNodeRects := make([]geometry.Rect, 0, len(nodes)*2)
	for _, n := range nodes {
		rects[n.ID] = n.Rect
		nodeParents[n.ID] = n.Parent
		allNodeRects = append(allNodeRects, n.Rect)
		if n.LabelRect != nil {
			hasBottomLabel[n.ID] = true
			allNodeRects = append(allNodeRects, *n.LabelRect)
		}
	}
	containerMap := make(map[string]geometry.ContainerBox, len(containers))
	for _, c := range containers {
		rects[c.ID] = c.Rect
		containerMap[c.ID] = c
	}

	ports := distributePortsWithLabels(edges, rects, hasBottomLabel)
	routed := make([]geometry.RoutedEdge, 0, len(edges))
	usedSegments := make([]segmentPair, 0, len(edges)*4)
	placedLabels := make([]geometry.Rect, 0, len(edges))

	for _, e := range edges {
		pa := ports[e.ID]
		re := geometry.RoutedEdge{
			ID:       e.ID,
			Source:   e.Source,
			Target:   e.Target,
			Label:    e.Label,
			Protocol: e.Protocol,
			Kind:     e.Kind,
			Dashed:   e.Kind == ir.KindAsync || e.Kind == ir.KindReturn || e.Kind == ir.KindObserve || e.Kind == ir.KindConfig,
			SelfCall: e.Source == e.Target,
			ExitX:    pa.ExitX,
			ExitY:    pa.ExitY,
			EntryX:   pa.EntryX,
			EntryY:   pa.EntryY,
		}

		srcRect, okSrc := rects[e.Source]
		dstRect, okDst := rects[e.Target]
		if !okSrc || !okDst {
			routed = append(routed, re)
			continue
		}

		pStart := srcRect.PortPoint(pa.ExitX, pa.ExitY)
		pEnd := dstRect.PortPoint(pa.EntryX, pa.EntryY)

		if re.SelfCall {
			wps := []geometry.Point{
				{X: pStart.X + 30, Y: pStart.Y},
				{X: pStart.X + 30, Y: pEnd.Y + 30},
				{X: pEnd.X, Y: pEnd.Y + 30},
			}
			re.Waypoints = wps
			re.LabelPos = &geometry.Point{X: pStart.X + 30, Y: geometry.Snap((pStart.Y + pEnd.Y + 30) / 2)}
			routed = append(routed, re)
			continue
		}

		srcAnc := buildAncestors(e.Source, nodeParents, containerMap)
		dstAnc := buildAncestors(e.Target, nodeParents, containerMap)

		obstacles := make([]geometry.Rect, 0, len(nodes)*2+len(containers))
		for _, n := range nodes {
			// Always treat pure-icon bottom LabelRects as obstacles even for connected endpoints.
			if n.LabelRect != nil {
				obstacles = append(obstacles, *n.LabelRect)
			}
			if n.ID == e.Source || n.ID == e.Target {
				continue
			}
			obstacles = append(obstacles, n.Rect)
		}
		for _, c := range containers {
			if c.ID == e.Source || c.ID == e.Target || srcAnc[c.ID] || dstAnc[c.ID] {
				continue
			}
			obstacles = append(obstacles, c.Rect)
		}

		poly := findOrthogonalPath(pStart, pEnd, srcRect, dstRect, pa.ExitSide, pa.EntrySide, obstacles, usedSegments)
		if len(poly) > 2 {
			re.Waypoints = poly[1 : len(poly)-1]
		}
		if lp, lr := computeSmartLabelPos(poly, formatRouterEdgeLabel(e.Label, e.Protocol), allNodeRects, containers, placedLabels); lp != nil {
			re.LabelPos = lp
			placedLabels = append(placedLabels, lr)
		}
		for i := 0; i < len(poly)-1; i++ {
			if poly[i] != poly[i+1] {
				usedSegments = append(usedSegments, segmentPair{a: poly[i], b: poly[i+1]})
			}
		}
		routed = append(routed, re)
	}

	return routed
}

func buildAncestors(id string, nodeParents map[string]string, containers map[string]geometry.ContainerBox) map[string]bool {
	anc := map[string]bool{}
	parent := nodeParents[id]
	if parent == "" {
		if c, ok := containers[id]; ok {
			parent = c.Parent
		}
	}
	for parent != "" {
		if anc[parent] {
			break
		}
		anc[parent] = true
		c, ok := containers[parent]
		if !ok {
			break
		}
		parent = c.Parent
	}
	return anc
}

func collectEdgeObstacles(
	src, dst string,
	allRects map[string]geometry.Rect,
	nodeObstacles map[string]geometry.Rect,
	containers []geometry.ContainerBox,
) []geometry.Rect {
	srcRect := allRects[src]
	dstRect := allRects[dst]
	obstacles := make([]geometry.Rect, 0, len(nodeObstacles)+len(containers))
	for id, r := range nodeObstacles {
		if id == src || id == dst {
			continue
		}
		obstacles = append(obstacles, r)
	}
	for _, c := range containers {
		if c.ID == src || c.ID == dst {
			continue
		}
		// Skip container if it encloses src or dst.
		if c.Rect.ContainsWithPadding(srcRect, 0, 0, 0) || c.Rect.ContainsWithPadding(dstRect, 0, 0, 0) {
			continue
		}
		obstacles = append(obstacles, c.Rect)
	}
	return obstacles
}

type segmentPair struct {
	a, b geometry.Point
}

func findOrthogonalPath(
	pStart, pEnd geometry.Point,
	srcRect, dstRect geometry.Rect,
	exitSide, entrySide Side,
	obstacles []geometry.Rect,
	usedSegments []segmentPair,
) []geometry.Point {
	const obsPad = 6

	inflatedObstacles := make([]geometry.Rect, 0, len(obstacles))
	for _, r := range obstacles {
		inflatedObstacles = append(inflatedObstacles, inflateRect(r, obsPad))
	}

	// Fast path: 0-bend collinear straight connection moving strictly outward/inward.
	if pStart != pEnd && exitSide == oppositeSide(entrySide) {
		straight := (pStart.X == pEnd.X && isVerticalSide(exitSide) && matchesOutwardDir(0, pEnd.Y-pStart.Y, exitSide)) ||
			(pStart.Y == pEnd.Y && !isVerticalSide(exitSide) && matchesOutwardDir(pEnd.X-pStart.X, 0, exitSide))
		if straight && !hitsAnyObstacle(pStart, pEnd, inflatedObstacles) {
			return []geometry.Point{pStart, pEnd}
		}
	}

	stub := chooseStubLen(pStart, pEnd, exitSide, entrySide)
	pOut := stubPoint(pStart, exitSide, stub)
	pIn := stubPoint(pEnd, entrySide, stub)

	// Guard against intermediate segments folding back across or sliding flush along src/dst.
	routedObstacles := make([]geometry.Rect, 0, len(inflatedObstacles)+2)
	routedObstacles = append(routedObstacles, inflatedObstacles...)
	if stub >= 10 {
		infSrc := inflateRect(srcRect, obsPad)
		if !pointStrictlyInsideRect(pOut, infSrc) && !pointStrictlyInsideRect(pIn, infSrc) {
			routedObstacles = append(routedObstacles, infSrc)
		}
		infDst := inflateRect(dstRect, obsPad)
		if !pointStrictlyInsideRect(pOut, infDst) && !pointStrictlyInsideRect(pIn, infDst) {
			routedObstacles = append(routedObstacles, infDst)
		}
	}

	// Fast path: valid L-route (perpendicular sides only) or stub-preserving Z-route.
	if candidates := simpleCandidates(pStart, pOut, pIn, pEnd, exitSide, entrySide, stub); len(candidates) > 0 {
		bestIdx := -1
		bestPenalty := math.MaxInt
		for i, cand := range candidates {
			if !hasValidStubs(cand, exitSide, entrySide, stub) {
				continue
			}
			if !pathClear(cand, obstacles) {
				continue
			}
			if !stubInnerClear(cand, pOut, pIn, stub, routedObstacles) {
				continue
			}
			pen := pathCrossPenalty(cand, usedSegments) + len(cand)*20
			if pen < bestPenalty {
				bestPenalty = pen
				bestIdx = i
			}
		}
		if bestIdx >= 0 && bestPenalty < 200 {
			return candidates[bestIdx]
		}
	}

	// Try Dijkstra on the snapped corridor grid between pOut and pIn with 6px-inflated obstacles.
	if stub >= 10 {
		xs, ys := buildCorridorGrid(pOut, pIn, routedObstacles)
		startIdx := gridIndex{x: sort.SearchInts(xs, pOut.X), y: sort.SearchInts(ys, pOut.Y)}
		endIdx := gridIndex{x: sort.SearchInts(xs, pIn.X), y: sort.SearchInts(ys, pIn.Y)}
		if inner := dijkstraGrid(xs, ys, startIdx, endIdx, exitSide, entrySide, true, routedObstacles, usedSegments); len(polyValid(inner)) > 0 {
			cand := simplifyPolyline(append(append([]geometry.Point{pStart}, inner...), pEnd))
			if hasValidStubs(cand, exitSide, entrySide, stub) && pathClear(cand, obstacles) {
				return cand
			}
		}

		// Retry with uninflated obstacles for ultra-tight layouts while preserving stubs.
		xs2, ys2 := buildCorridorGrid(pOut, pIn, obstacles)
		s2 := gridIndex{x: sort.SearchInts(xs2, pOut.X), y: sort.SearchInts(ys2, pOut.Y)}
		e2 := gridIndex{x: sort.SearchInts(xs2, pIn.X), y: sort.SearchInts(ys2, pIn.Y)}
		if inner := dijkstraGrid(xs2, ys2, s2, e2, exitSide, entrySide, true, obstacles, usedSegments); len(polyValid(inner)) > 0 {
			cand := simplifyPolyline(append(append([]geometry.Point{pStart}, inner...), pEnd))
			if hasValidStubs(cand, exitSide, entrySide, stub) && pathClear(cand, obstacles) {
				return cand
			}
		}
	}

	// Fallback: direct grid search from pStart to pEnd enforcing outward/inward port directions.
	xs, ys := buildCorridorGrid(pStart, pEnd, obstacles)
	startIdx := gridIndex{x: sort.SearchInts(xs, pStart.X), y: sort.SearchInts(ys, pStart.Y)}
	endIdx := gridIndex{x: sort.SearchInts(xs, pEnd.X), y: sort.SearchInts(ys, pEnd.Y)}
	if path := dijkstraGrid(xs, ys, startIdx, endIdx, exitSide, entrySide, false, obstacles, usedSegments); len(polyValid(path)) > 0 {
		return simplifyPolyline(path)
	}

	// Guaranteed fallback along outer perimeter corridor via pOut and pIn.
	minY := min(pOut.Y, pIn.Y)
	for _, r := range obstacles {
		if r.Y-40 < minY {
			minY = r.Y - 40
		}
	}
	outerY := geometry.Snap(minY)
	return simplifyPolyline([]geometry.Point{
		pStart,
		pOut,
		{X: pOut.X, Y: outerY},
		{X: pIn.X, Y: outerY},
		pIn,
		pEnd,
	})
}

func stubInnerClear(poly []geometry.Point, pOut, pIn geometry.Point, stub int, routedObstacles []geometry.Rect) bool {
	if stub < 10 {
		return true
	}
	if len(poly) == 2 {
		return !hitsAnyObstacle(poly[0], poly[1], routedObstacles)
	}
	// If the path is an L-bend [pStart, corner, pEnd], check corner-adjacent sub-segments outside stubs.
	if len(poly) == 3 {
		corner := poly[1]
		if hitsAnyObstacle(pOut, corner, routedObstacles) || hitsAnyObstacle(corner, pIn, routedObstacles) {
			return false
		}
		return true
	}
	// Check every segment strictly between pOut and pIn (plus any extended first/last segment beyond pOut/pIn).
	for i := 0; i < len(poly)-1; i++ {
		a, b := poly[i], poly[i+1]
		if i == 0 {
			a = pOut
		}
		if i == len(poly)-2 {
			b = pIn
		}
		if a == b {
			continue
		}
		if hitsAnyObstacle(a, b, routedObstacles) {
			return false
		}
	}
	return true
}

func hasValidStubs(poly []geometry.Point, exitSide, entrySide Side, stub int) bool {
	if len(poly) < 2 {
		return false
	}
	p0, p1 := poly[0], poly[1]
	dx0, dy0 := p1.X-p0.X, p1.Y-p0.Y
	if !matchesOutwardDir(dx0, dy0, exitSide) {
		return false
	}
	if stub > 0 && absInt(dx0)+absInt(dy0) < stub {
		return false
	}
	pn1, pn := poly[len(poly)-2], poly[len(poly)-1]
	dxN, dyN := pn.X-pn1.X, pn.Y-pn1.Y
	if !matchesInwardDir(dxN, dyN, entrySide) {
		return false
	}
	if stub > 0 && absInt(dxN)+absInt(dyN) < stub {
		return false
	}
	return true
}

func polyValid(p []geometry.Point) []geometry.Point {
	if len(p) < 2 {
		return nil
	}
	return p
}

func simpleCandidates(pStart, pOut, pIn, pEnd geometry.Point, exitSide, entrySide Side, stub int) [][]geometry.Point {
	var cands [][]geometry.Point

	// 1-bend L-route is ONLY valid when exitSide and entrySide are perpendicular.
	if isVerticalSide(exitSide) != isVerticalSide(entrySide) {
		var corner geometry.Point
		if isVerticalSide(exitSide) {
			corner = geometry.Point{X: pStart.X, Y: pEnd.Y}
		} else {
			corner = geometry.Point{X: pEnd.X, Y: pStart.Y}
		}
		lRoute := simplifyPolyline([]geometry.Point{pStart, corner, pEnd})
		if hasValidStubs(lRoute, exitSide, entrySide, stub) {
			cands = append(cands, lRoute)
		}
	}

	// Z-routes strictly via pOut and pIn.
	if isVerticalSide(exitSide) && isVerticalSide(entrySide) {
		midY := geometry.Snap((pOut.Y + pIn.Y) / 2)
		for _, y := range []int{midY, pOut.Y, pIn.Y} {
			cand := simplifyPolyline([]geometry.Point{
				pStart,
				pOut,
				{X: pOut.X, Y: y},
				{X: pIn.X, Y: y},
				pIn,
				pEnd,
			})
			cands = append(cands, cand)
		}
	} else if !isVerticalSide(exitSide) && !isVerticalSide(entrySide) {
		midX := geometry.Snap((pOut.X + pIn.X) / 2)
		for _, x := range []int{midX, pOut.X, pIn.X} {
			cand := simplifyPolyline([]geometry.Point{
				pStart,
				pOut,
				{X: x, Y: pOut.Y},
				{X: x, Y: pIn.Y},
				pIn,
				pEnd,
			})
			cands = append(cands, cand)
		}
	} else {
		// Perpendicular sides with 2-bend/3-bend alternatives via pOut/pIn.
		if isVerticalSide(exitSide) {
			midY := geometry.Snap((pOut.Y + pIn.Y) / 2)
			midX := geometry.Snap((pOut.X + pIn.X) / 2)
			cands = append(cands,
				simplifyPolyline([]geometry.Point{pStart, pOut, {X: pOut.X, Y: pIn.Y}, pIn, pEnd}),
				simplifyPolyline([]geometry.Point{pStart, pOut, {X: pOut.X, Y: midY}, {X: pIn.X, Y: midY}, pIn, pEnd}),
				simplifyPolyline([]geometry.Point{pStart, pOut, {X: midX, Y: pOut.Y}, {X: midX, Y: pIn.Y}, pIn, pEnd}),
			)
		} else {
			midX := geometry.Snap((pOut.X + pIn.X) / 2)
			midY := geometry.Snap((pOut.Y + pIn.Y) / 2)
			cands = append(cands,
				simplifyPolyline([]geometry.Point{pStart, pOut, {X: pIn.X, Y: pOut.Y}, pIn, pEnd}),
				simplifyPolyline([]geometry.Point{pStart, pOut, {X: midX, Y: pOut.Y}, {X: midX, Y: pIn.Y}, pIn, pEnd}),
				simplifyPolyline([]geometry.Point{pStart, pOut, {X: pOut.X, Y: midY}, {X: pIn.X, Y: midY}, pIn, pEnd}),
			)
		}
	}
	return cands
}

func buildCorridorGrid(pStart, pEnd geometry.Point, obstacles []geometry.Rect) ([]int, []int) {
	xSet := map[int]bool{
		pStart.X:      true,
		pEnd.X:        true,
		pStart.X - 20: true,
		pStart.X + 20: true,
		pEnd.X - 20:   true,
		pEnd.X + 20:   true,
	}
	ySet := map[int]bool{
		pStart.Y:      true,
		pEnd.Y:        true,
		pStart.Y - 20: true,
		pStart.Y + 20: true,
		pEnd.Y - 20:   true,
		pEnd.Y + 20:   true,
	}

	minX, maxX := min(pStart.X, pEnd.X), max(pStart.X, pEnd.X)
	minY, maxY := min(pStart.Y, pEnd.Y), max(pStart.Y, pEnd.Y)

	for _, r := range obstacles {
		for _, dx := range []int{r.X - 30, r.X - 20, r.X - 10, r.Right() + 10, r.Right() + 20, r.Right() + 30} {
			xSet[geometry.Snap(dx)] = true
		}
		for _, dy := range []int{r.Y - 30, r.Y - 20, r.Y - 10, r.Bottom() + 10, r.Bottom() + 20, r.Bottom() + 30} {
			ySet[geometry.Snap(dy)] = true
		}
		if r.X < minX {
			minX = r.X
		}
		if r.Right() > maxX {
			maxX = r.Right()
		}
		if r.Y < minY {
			minY = r.Y
		}
		if r.Bottom() > maxY {
			maxY = r.Bottom()
		}
	}

	xSet[geometry.Snap(minX-40)] = true
	xSet[geometry.Snap(maxX+40)] = true
	ySet[geometry.Snap(minY-40)] = true
	ySet[geometry.Snap(maxY+40)] = true

	xs := sortedKeys(xSet)
	ys := sortedKeys(ySet)

	// Add corridor midpoints between adjacent box bands for cleaner spacing.
	extraX := make([]int, 0, len(xs))
	for i := 0; i < len(xs)-1; i++ {
		if xs[i+1]-xs[i] >= 40 {
			extraX = append(extraX, geometry.Snap((xs[i]+xs[i+1])/2))
		}
	}
	for _, x := range extraX {
		xSet[x] = true
	}
	extraY := make([]int, 0, len(ys))
	for i := 0; i < len(ys)-1; i++ {
		if ys[i+1]-ys[i] >= 40 {
			extraY = append(extraY, geometry.Snap((ys[i]+ys[i+1])/2))
		}
	}
	for _, y := range extraY {
		ySet[y] = true
	}

	return sortedKeys(xSet), sortedKeys(ySet)
}

func sortedKeys(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

type gridIndex struct {
	x, y int
}

type searchState struct {
	x, y int
	dir  int // 0: start, 1: horiz, 2: vert
}

type pqItem struct {
	state searchState
	cost  int
	idx   int
}

type minHeap []pqItem

func (h minHeap) Len() int           { return len(h) }
func (h minHeap) Less(i, j int) bool { return h[i].cost < h[j].cost }
func (h minHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i]; h[i].idx = i; h[j].idx = j }
func (h *minHeap) Push(x any) {
	item := x.(pqItem)
	item.idx = len(*h)
	*h = append(*h, item)
}
func (h *minHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
}

func dijkstraGrid(
	xs, ys []int,
	start, end gridIndex,
	exitSide, entrySide Side,
	usingStubs bool,
	obstacles []geometry.Rect,
	usedSegments []segmentPair,
) []geometry.Point {
	dist := make(map[searchState]int)
	prev := make(map[searchState]searchState)
	startState := searchState{x: start.x, y: start.y, dir: 0}
	dist[startState] = 0

	pq := &minHeap{{state: startState, cost: 0}}
	heap.Init(pq)

	dirs := [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}}

	var found *searchState
	for pq.Len() > 0 {
		cur := heap.Pop(pq).(pqItem)
		if cur.cost > dist[cur.state] {
			continue
		}
		if cur.state.x == end.x && cur.state.y == end.y {
			s := cur.state
			found = &s
			break
		}

		p1 := geometry.Point{X: xs[cur.state.x], Y: ys[cur.state.y]}
		for _, d := range dirs {
			nx, ny := cur.state.x+d[0], cur.state.y+d[1]
			if nx < 0 || nx >= len(xs) || ny < 0 || ny >= len(ys) {
				continue
			}

			// Enforce outward direction on first step (or disallow immediate fold-back when already on stub).
			if cur.state.dir == 0 {
				if usingStubs {
					if matchesInwardDir(d[0], d[1], exitSide) {
						continue
					}
				} else if !matchesOutwardDir(d[0], d[1], exitSide) {
					continue
				}
			}

			p2 := geometry.Point{X: xs[nx], Y: ys[ny]}
			if hitsAnyObstacle(p1, p2, obstacles) {
				continue
			}

			ndir := 1
			if d[1] != 0 {
				ndir = 2
			}
			// Enforce inward direction on final step (or disallow approaching from target side when already on stub).
			if nx == end.x && ny == end.y {
				if usingStubs {
					if matchesOutwardDir(d[0], d[1], entrySide) {
						continue
					}
				} else if !matchesInwardDir(d[0], d[1], entrySide) {
					continue
				}
			}

			stepLen := absInt(p2.X-p1.X) + absInt(p2.Y-p1.Y)
			bendPenalty := 0
			if cur.state.dir != 0 && cur.state.dir != ndir {
				bendPenalty = 45
			}
			segPen := segmentUsagePenalty(p1, p2, usedSegments)
			ncost := cur.cost + stepLen + bendPenalty + segPen

			ns := searchState{x: nx, y: ny, dir: ndir}
			if old, ok := dist[ns]; !ok || ncost < old {
				dist[ns] = ncost
				prev[ns] = cur.state
				heap.Push(pq, pqItem{state: ns, cost: ncost})
			}
		}
	}

	if found == nil {
		return nil
	}
	var rev []geometry.Point
	cur := *found
	for {
		rev = append(rev, geometry.Point{X: xs[cur.x], Y: ys[cur.y]})
		if cur == startState {
			break
		}
		cur = prev[cur]
	}
	slices.Reverse(rev)
	return rev
}

func matchesOutwardDir(dx, dy int, side Side) bool {
	switch side {
	case SideTop:
		return dy < 0
	case SideBottom:
		return dy > 0
	case SideLeft:
		return dx < 0
	case SideRight:
		return dx > 0
	default:
		return true
	}
}

func matchesInwardDir(dx, dy int, side Side) bool {
	switch side {
	case SideTop:
		return dy > 0
	case SideBottom:
		return dy < 0
	case SideLeft:
		return dx > 0
	case SideRight:
		return dx < 0
	default:
		return true
	}
}

func pathClear(poly []geometry.Point, obstacles []geometry.Rect) bool {
	for i := 0; i < len(poly)-1; i++ {
		if hitsAnyObstacle(poly[i], poly[i+1], obstacles) {
			return false
		}
	}
	return true
}

func hitsAnyObstacle(p1, p2 geometry.Point, obstacles []geometry.Rect) bool {
	for _, r := range obstacles {
		if segHitsRectInterior(p1, p2, r) {
			return true
		}
	}
	return false
}

func segHitsRectInterior(p1, p2 geometry.Point, r geometry.Rect) bool {
	if p1.Y == p2.Y {
		y := p1.Y
		if y <= r.Y || y >= r.Bottom() {
			return false
		}
		minX, maxX := min(p1.X, p2.X), max(p1.X, p2.X)
		return maxX > r.X && minX < r.Right()
	}
	if p1.X == p2.X {
		x := p1.X
		if x <= r.X || x >= r.Right() {
			return false
		}
		minY, maxY := min(p1.Y, p2.Y), max(p1.Y, p2.Y)
		return maxY > r.Y && minY < r.Bottom()
	}
	return true
}

func pathCrossPenalty(poly []geometry.Point, used []segmentPair) int {
	total := 0
	for i := 0; i < len(poly)-1; i++ {
		total += segmentUsagePenalty(poly[i], poly[i+1], used)
	}
	return total
}

func segmentUsagePenalty(p1, p2 geometry.Point, used []segmentPair) int {
	pen := 0
	for _, seg := range used {
		if segOverlapCollinear(p1, p2, seg.a, seg.b) {
			pen += 400
		} else if segCross(p1, p2, seg.a, seg.b) {
			pen += 120
		}
	}
	return pen
}

func segOverlapCollinear(a1, a2, b1, b2 geometry.Point) bool {
	if a1.Y == a2.Y && b1.Y == b2.Y && a1.Y == b1.Y {
		return max(min(a1.X, a2.X), min(b1.X, b2.X)) < min(max(a1.X, a2.X), max(b1.X, b2.X))
	}
	if a1.X == a2.X && b1.X == b2.X && a1.X == b1.X {
		return max(min(a1.Y, a2.Y), min(b1.Y, b2.Y)) < min(max(a1.Y, a2.Y), max(b1.Y, b2.Y))
	}
	return false
}

func segCross(a1, a2, b1, b2 geometry.Point) bool {
	aHoriz := a1.Y == a2.Y
	bHoriz := b1.Y == b2.Y
	if aHoriz == bHoriz {
		return false
	}
	if !aHoriz {
		a1, a2, b1, b2 = b1, b2, a1, a2
	}
	aMinX, aMaxX := min(a1.X, a2.X), max(a1.X, a2.X)
	bMinY, bMaxY := min(b1.Y, b2.Y), max(b1.Y, b2.Y)
	return b1.X > aMinX && b1.X < aMaxX && a1.Y > bMinY && a1.Y < bMaxY
}

func simplifyPolyline(pts []geometry.Point) []geometry.Point {
	if len(pts) <= 2 {
		return pts
	}
	dedup := make([]geometry.Point, 0, len(pts))
	for _, p := range pts {
		if len(dedup) == 0 || dedup[len(dedup)-1] != p {
			dedup = append(dedup, p)
		}
	}
	if len(dedup) <= 2 {
		return dedup
	}
	out := []geometry.Point{dedup[0]}
	for i := 1; i < len(dedup)-1; i++ {
		prev := out[len(out)-1]
		cur := dedup[i]
		next := dedup[i+1]
		if (prev.X == cur.X && cur.X == next.X) || (prev.Y == cur.Y && cur.Y == next.Y) {
			continue
		}
		out = append(out, cur)
	}
	out = append(out, dedup[len(dedup)-1])
	return out
}

func formatRouterEdgeLabel(label, protocol string) string {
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
	return l + " (" + p + ")"
}

func computeSmartLabelPos(
	poly []geometry.Point,
	displayText string,
	allNodeRects []geometry.Rect,
	containers []geometry.ContainerBox,
	placedLabels []geometry.Rect,
) (*geometry.Point, geometry.Rect) {
	if len(poly) < 2 || strings.TrimSpace(displayText) == "" {
		return nil, geometry.Rect{}
	}

	textLen := len([]rune(displayText))
	pillW := min(220, max(50, textLen*7+18))
	pillH := 24

	pStart := poly[0]
	pEnd := poly[len(poly)-1]

	containerHeaders := make([]geometry.Rect, 0, len(containers))
	for _, c := range containers {
		containerHeaders = append(containerHeaders, geometry.Rect{
			X: c.Rect.X,
			Y: c.Rect.Y,
			W: c.Rect.W,
			H: 36,
		})
	}

	type candPoint struct {
		pt          geometry.Point
		distFromMid int
		segLen      int
	}
	var cands []candPoint

	for i := 0; i < len(poly)-1; i++ {
		p1, p2 := poly[i], poly[i+1]
		segLen := absInt(p2.X-p1.X) + absInt(p2.Y-p1.Y)
		if segLen <= 0 {
			continue
		}
		mid := geometry.Point{
			X: geometry.Snap((p1.X + p2.X) / 2),
			Y: geometry.Snap((p1.Y + p2.Y) / 2),
		}
		cands = append(cands, candPoint{pt: mid, distFromMid: 0, segLen: segLen})

		if segLen >= 40 {
			if p1.Y == p2.Y {
				minX, maxX := min(p1.X, p2.X), max(p1.X, p2.X)
				for x := geometry.Snap(minX + 10); x <= maxX-10; x += 10 {
					pt := geometry.Point{X: x, Y: geometry.Snap(p1.Y)}
					cands = append(cands, candPoint{pt: pt, distFromMid: absInt(pt.X - mid.X), segLen: segLen})
				}
			} else if p1.X == p2.X {
				minY, maxY := min(p1.Y, p2.Y), max(p1.Y, p2.Y)
				for y := geometry.Snap(minY + 10); y <= maxY-10; y += 10 {
					pt := geometry.Point{X: geometry.Snap(p1.X), Y: y}
					cands = append(cands, candPoint{pt: pt, distFromMid: absInt(pt.Y - mid.Y), segLen: segLen})
				}
			}
		}
	}

	if len(cands) == 0 {
		fallback := computeLabelPos(poly)
		if fallback == nil {
			return nil, geometry.Rect{}
		}
		lr := geometry.Rect{X: fallback.X - pillW/2, Y: fallback.Y - pillH/2, W: pillW, H: pillH}
		return fallback, lr
	}

	bestScore := math.MaxInt
	bestPt := cands[0].pt
	bestRect := geometry.Rect{X: bestPt.X - pillW/2, Y: bestPt.Y - pillH/2, W: pillW, H: pillH}

	for _, c := range cands {
		pt := geometry.Point{X: geometry.Snap(c.pt.X), Y: geometry.Snap(c.pt.Y)}
		lr := geometry.Rect{X: pt.X - pillW/2, Y: pt.Y - pillH/2, W: pillW, H: pillH}
		score := c.distFromMid/5 - min(c.segLen, 300)/10

		// Prefer candidates at least 20px away from source and target port anchors.
		if absInt(pt.X-pStart.X)+absInt(pt.Y-pStart.Y) < 20 {
			score += 500
		}
		if absInt(pt.X-pEnd.X)+absInt(pt.Y-pEnd.Y) < 20 {
			score += 500
		}

		for _, nr := range allNodeRects {
			if area := rectOverlapArea(lr, nr); area > 0 {
				score += 10000 + area
			}
		}
		for _, hdr := range containerHeaders {
			if area := rectOverlapArea(lr, hdr); area > 0 {
				score += 8000 + area
			}
		}
		for _, prev := range placedLabels {
			if area := rectOverlapArea(lr, prev); area > 0 {
				score += 4000 + area
			}
		}
		for _, ct := range containers {
			if rectStraddlesContainerBorder(lr, ct.Rect) {
				score += 600
			}
		}

		if score < bestScore {
			bestScore = score
			bestPt = pt
			bestRect = lr
		}
	}

	return &bestPt, bestRect
}

func rectOverlapArea(a, b geometry.Rect) int {
	ox := min(a.Right(), b.Right()) - max(a.X, b.X)
	if ox <= 0 {
		return 0
	}
	oy := min(a.Bottom(), b.Bottom()) - max(a.Y, b.Y)
	if oy <= 0 {
		return 0
	}
	return ox * oy
}

func rectStraddlesContainerBorder(lr, cr geometry.Rect) bool {
	if lr.Right() <= cr.X || lr.X >= cr.Right() {
		// Check vertical borders only if vertically overlapping container.
		if lr.Bottom() > cr.Y && lr.Y < cr.Bottom() {
			if absInt(lr.Center().X-cr.X) <= 10 || absInt(lr.Center().X-cr.Right()) <= 10 {
				return true
			}
		}
		return false
	}
	if lr.Bottom() > cr.Y && lr.Y < cr.Bottom() {
		if absInt(lr.Center().X-cr.X) <= 10 || absInt(lr.Center().X-cr.Right()) <= 10 {
			return true
		}
		if lr.Y < cr.Bottom() && lr.Bottom() > cr.Bottom() && absInt(lr.Center().Y-cr.Bottom()) <= 10 {
			return true
		}
	}
	return false
}

func computeLabelPos(poly []geometry.Point) *geometry.Point {
	if len(poly) < 2 {
		return nil
	}
	bestLen := -1
	var mid geometry.Point
	for i := 0; i < len(poly)-1; i++ {
		p1, p2 := poly[i], poly[i+1]
		segLen := absInt(p2.X-p1.X) + absInt(p2.Y-p1.Y)
		if segLen > bestLen {
			bestLen = segLen
			mid = geometry.Point{
				X: geometry.Snap((p1.X + p2.X) / 2),
				Y: geometry.Snap((p1.Y + p2.Y) / 2),
			}
		}
	}
	if bestLen <= 0 {
		return nil
	}
	return &mid
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
