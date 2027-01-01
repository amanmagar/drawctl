package geometry

import (
	"fmt"
	"strings"
)

const (
	minContainerTopPad    = 30
	minContainerSidePad   = 10
	minContainerBottomPad = 10
)

// IssueKind categorizes a computational-geometry validation violation.
type IssueKind string

const (
	IssueUnsnapped        IssueKind = "unsnapped"
	IssueNodeOverlap      IssueKind = "node_overlap"
	IssueContainerEscape  IssueKind = "container_escape"
	IssueEdgeThroughBox   IssueKind = "edge_through_box"
	IssueNonOrthogonal    IssueKind = "non_orthogonal_edge"
	IssueSequenceOverlap  IssueKind = "sequence_overlap"
	IssueLegendOverlap    IssueKind = "legend_overlap"
	IssueInvalidDimension IssueKind = "invalid_dimension"
)

// ValidationIssue records a single geometry violation inside a SolvedView.
type ValidationIssue struct {
	ViewIndex int       `json:"view_index"`
	ViewType  string    `json:"view_type"`
	Kind      IssueKind `json:"kind"`
	ElementID string    `json:"element_id,omitempty"`
	OtherID   string    `json:"other_id,omitempty"`
	Message   string    `json:"message"`
}

// ValidationReport summarizes geometry check results and edge-crossing metrics.
type ValidationReport struct {
	Issues        []ValidationIssue `json:"issues"`
	EdgeCrossings int               `json:"edge_crossings"`
}

// Valid reports whether zero geometry violations were detected.
func (r *ValidationReport) Valid() bool {
	return r != nil && len(r.Issues) == 0
}

// Err converts a failing ValidationReport into a *ValidationError, or returns nil.
func (r *ValidationReport) Err() error {
	if r == nil || len(r.Issues) == 0 {
		return nil
	}
	return &ValidationError{Report: r}
}

// ValidationError is returned when geometry validation fails.
type ValidationError struct {
	Report *ValidationReport
}

func (e *ValidationError) Error() string {
	if e == nil || e.Report == nil || len(e.Report.Issues) == 0 {
		return "geometry validation failed"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "geometry validation failed with %d issue(s) (edge_crossings=%d):\n",
		len(e.Report.Issues), e.Report.EdgeCrossings)
	for _, iss := range e.Report.Issues {
		fmt.Fprintf(&b, "  - [%s] view[%d](%s) %s: %s\n",
			iss.Kind, iss.ViewIndex, iss.ViewType, iss.ElementID, iss.Message)
	}
	return strings.TrimRight(b.String(), "\n")
}

// ValidateWorkbook runs strict geometry checks on every view in wb.
func ValidateWorkbook(wb *SolvedWorkbook) *ValidationReport {
	report := &ValidationReport{
		Issues: []ValidationIssue{},
	}
	if wb == nil {
		report.Issues = append(report.Issues, ValidationIssue{
			ViewIndex: -1,
			Kind:      IssueInvalidDimension,
			Message:   "solved workbook is nil",
		})
		return report
	}
	for i := range wb.Views {
		vr := validateViewAt(i, &wb.Views[i])
		report.Issues = append(report.Issues, vr.Issues...)
		report.EdgeCrossings += vr.EdgeCrossings
	}
	return report
}

// ValidateView runs strict geometry checks on a single SolvedView.
func ValidateView(sv *SolvedView) *ValidationReport {
	return validateViewAt(0, sv)
}

func validateViewAt(viewIdx int, sv *SolvedView) *ValidationReport {
	report := &ValidationReport{
		Issues: []ValidationIssue{},
	}
	if sv == nil {
		report.Issues = append(report.Issues, ValidationIssue{
			ViewIndex: viewIdx,
			Kind:      IssueInvalidDimension,
			Message:   "solved view is nil",
		})
		return report
	}

	vt := sv.Type
	addIssue := func(kind IssueKind, elemID, otherID, msg string) {
		report.Issues = append(report.Issues, ValidationIssue{
			ViewIndex: viewIdx,
			ViewType:  vt,
			Kind:      kind,
			ElementID: elemID,
			OtherID:   otherID,
			Message:   msg,
		})
	}

	checkRect := func(id string, r Rect) {
		if r.W <= 0 || r.H <= 0 {
			addIssue(IssueInvalidDimension, id, "", fmt.Sprintf("non-positive dimensions %dx%d", r.W, r.H))
		}
		if !IsSnapped(r.X) || !IsSnapped(r.Y) || !IsSnapped(r.W) || !IsSnapped(r.H) {
			addIssue(IssueUnsnapped, id, "", fmt.Sprintf("rect %+v is not snapped to %dpx grid", r, GridSize))
		}
	}

	containerMap := make(map[string]ContainerBox, len(sv.Containers))
	for _, c := range sv.Containers {
		checkRect(c.ID, c.Rect)
		containerMap[c.ID] = c
	}

	nodeMap := make(map[string]PositionedNode, len(sv.Nodes))
	for _, n := range sv.Nodes {
		checkRect(n.ID, n.Rect)
		if n.LabelRect != nil {
			checkRect(n.ID+"#label", *n.LabelRect)
		}
		nodeMap[n.ID] = n
	}

	lifelineMap := make(map[string]Lifeline, len(sv.Lifelines))
	for _, ll := range sv.Lifelines {
		checkRect(ll.NodeID, ll.HeaderRect)
		if !IsSnapped(ll.X) || !IsSnapped(ll.TopY) || !IsSnapped(ll.BottomY) {
			addIssue(IssueUnsnapped, ll.NodeID, "", "lifeline coordinates must be snapped to 10px grid")
		}
		if ll.BottomY < ll.TopY {
			addIssue(IssueInvalidDimension, ll.NodeID, "", "lifeline bottom_y is less than top_y")
		}
		lifelineMap[ll.NodeID] = ll
	}

	for i, ab := range sv.Activations {
		checkRect(fmt.Sprintf("%s#act%d", ab.NodeID, i), ab.Rect)
	}
	for i, pb := range sv.PhaseBands {
		checkRect(fmt.Sprintf("phase#%d", i), pb.Rect)
	}
	if sv.LegendRect != nil {
		checkRect("legend", *sv.LegendRect)
	}

	// Build ancestor lookup for containers and nodes.
	isContainerAncestor := func(ancestorID, parentID string) bool {
		seen := map[string]bool{}
		curr := parentID
		for curr != "" {
			if curr == ancestorID {
				return true
			}
			if seen[curr] {
				return false
			}
			seen[curr] = true
			c, ok := containerMap[curr]
			if !ok {
				return false
			}
			curr = c.Parent
		}
		return false
	}

	// 1. Sibling node overlaps (including reserved bottom icon label rects).
	for i := 0; i < len(sv.Nodes); i++ {
		for j := i + 1; j < len(sv.Nodes); j++ {
			a, b := sv.Nodes[i], sv.Nodes[j]
			if a.Rect.Overlaps(b.Rect) {
				addIssue(
					IssueNodeOverlap,
					a.ID,
					b.ID,
					fmt.Sprintf("node %q %+v overlaps node %q %+v", a.ID, a.Rect, b.ID, b.Rect),
				)
			}
			if a.LabelRect != nil && a.LabelRect.Overlaps(b.Rect) {
				addIssue(
					IssueNodeOverlap,
					a.ID+"#label",
					b.ID,
					fmt.Sprintf("node %q label %+v overlaps node %q %+v", a.ID, *a.LabelRect, b.ID, b.Rect),
				)
			}
			if b.LabelRect != nil && b.LabelRect.Overlaps(a.Rect) {
				addIssue(
					IssueNodeOverlap,
					b.ID+"#label",
					a.ID,
					fmt.Sprintf("node %q label %+v overlaps node %q %+v", b.ID, *b.LabelRect, a.ID, a.Rect),
				)
			}
			if a.LabelRect != nil && b.LabelRect != nil && a.LabelRect.Overlaps(*b.LabelRect) {
				addIssue(
					IssueNodeOverlap,
					a.ID+"#label",
					b.ID+"#label",
					fmt.Sprintf("node %q label %+v overlaps node %q label %+v", a.ID, *a.LabelRect, b.ID, *b.LabelRect),
				)
			}
		}
	}

	// 2. Non-nested container overlaps.
	for i := 0; i < len(sv.Containers); i++ {
		for j := i + 1; j < len(sv.Containers); j++ {
			a, b := sv.Containers[i], sv.Containers[j]
			if isContainerAncestor(a.ID, b.Parent) || isContainerAncestor(b.ID, a.Parent) {
				continue
			}
			if a.Rect.Overlaps(b.Rect) {
				addIssue(
					IssueNodeOverlap,
					a.ID,
					b.ID,
					fmt.Sprintf("container %q %+v overlaps non-nested container %q %+v", a.ID, a.Rect, b.ID, b.Rect),
				)
			}
		}
	}

	// 3. Node vs non-ancestor container overlaps.
	for _, n := range sv.Nodes {
		for _, c := range sv.Containers {
			if isContainerAncestor(c.ID, n.Parent) {
				continue
			}
			if n.Rect.Overlaps(c.Rect) {
				addIssue(
					IssueNodeOverlap,
					n.ID,
					c.ID,
					fmt.Sprintf("node %q %+v overlaps non-ancestor container %q %+v", n.ID, n.Rect, c.ID, c.Rect),
				)
			}
			if n.LabelRect != nil && n.LabelRect.Overlaps(c.Rect) {
				addIssue(
					IssueNodeOverlap,
					n.ID+"#label",
					c.ID,
					fmt.Sprintf("node %q label %+v overlaps non-ancestor container %q %+v", n.ID, *n.LabelRect, c.ID, c.Rect),
				)
			}
		}
	}

	// 4. Container enclosure checks (top >= 30, sides/bottom >= 10).
	for _, n := range sv.Nodes {
		if n.Parent == "" {
			continue
		}
		parent, ok := containerMap[n.Parent]
		if !ok {
			addIssue(
				IssueContainerEscape,
				n.ID,
				n.Parent,
				fmt.Sprintf("node %q references missing parent container %q", n.ID, n.Parent),
			)
			continue
		}
		if !parent.Rect.ContainsWithPadding(n.Rect, minContainerTopPad, minContainerSidePad, minContainerBottomPad) {
			addIssue(
				IssueContainerEscape,
				n.ID,
				parent.ID,
				fmt.Sprintf("node %q %+v escapes parent container %q %+v (required padding top>=30, sides/bottom>=10)",
					n.ID, n.Rect, parent.ID, parent.Rect),
			)
		}
		if n.LabelRect != nil && !parent.Rect.ContainsWithPadding(*n.LabelRect, minContainerTopPad, minContainerSidePad, minContainerBottomPad) {
			addIssue(
				IssueContainerEscape,
				n.ID+"#label",
				parent.ID,
				fmt.Sprintf("node %q label %+v escapes parent container %q %+v (required padding top>=30, sides/bottom>=10)",
					n.ID, *n.LabelRect, parent.ID, parent.Rect),
			)
		}
	}
	for _, c := range sv.Containers {
		if c.Parent == "" {
			continue
		}
		parent, ok := containerMap[c.Parent]
		if !ok {
			addIssue(
				IssueContainerEscape,
				c.ID,
				c.Parent,
				fmt.Sprintf("container %q references missing parent container %q", c.ID, c.Parent),
			)
			continue
		}
		if !parent.Rect.ContainsWithPadding(c.Rect, minContainerTopPad, minContainerSidePad, minContainerBottomPad) {
			addIssue(
				IssueContainerEscape,
				c.ID,
				parent.ID,
				fmt.Sprintf("container %q %+v escapes parent container %q %+v (required padding top>=30, sides/bottom>=10)",
					c.ID, c.Rect, parent.ID, parent.Rect),
			)
		}
	}

	// 5. Sequence layout overlap checks.
	for i := 0; i < len(sv.Lifelines); i++ {
		for j := i + 1; j < len(sv.Lifelines); j++ {
			a, b := sv.Lifelines[i], sv.Lifelines[j]
			if a.HeaderRect.Overlaps(b.HeaderRect) {
				addIssue(
					IssueSequenceOverlap,
					a.NodeID,
					b.NodeID,
					fmt.Sprintf("lifeline header %q overlaps %q", a.NodeID, b.NodeID),
				)
			}
		}
	}
	for i, ab := range sv.Activations {
		actID := fmt.Sprintf("%s#act%d", ab.NodeID, i)
		for _, ll := range sv.Lifelines {
			if ab.Rect.Overlaps(ll.HeaderRect) {
				addIssue(
					IssueSequenceOverlap,
					actID,
					ll.NodeID,
					fmt.Sprintf("activation %q overlaps lifeline header %q", actID, ll.NodeID),
				)
			}
		}
		for j := i + 1; j < len(sv.Activations); j++ {
			other := sv.Activations[j]
			if ab.NodeID == other.NodeID {
				continue
			}
			if ab.Rect.Overlaps(other.Rect) {
				addIssue(
					IssueSequenceOverlap,
					actID,
					other.NodeID,
					fmt.Sprintf("activation %q overlaps activation on %q", actID, other.NodeID),
				)
			}
		}
	}

	// 6. Legend overlap checks against nodes, containers, lifelines, activations.
	if sv.LegendRect != nil {
		lr := *sv.LegendRect
		for _, n := range sv.Nodes {
			if lr.Overlaps(n.Rect) {
				addIssue(IssueLegendOverlap, "legend", n.ID, fmt.Sprintf("legend overlaps node %q", n.ID))
			}
			if n.LabelRect != nil && lr.Overlaps(*n.LabelRect) {
				addIssue(IssueLegendOverlap, "legend", n.ID+"#label", fmt.Sprintf("legend overlaps node %q label", n.ID))
			}
		}
		for _, c := range sv.Containers {
			if lr.Overlaps(c.Rect) {
				addIssue(IssueLegendOverlap, "legend", c.ID, fmt.Sprintf("legend overlaps container %q", c.ID))
			}
		}
		for _, ll := range sv.Lifelines {
			if lr.Overlaps(ll.HeaderRect) {
				addIssue(IssueLegendOverlap, "legend", ll.NodeID, fmt.Sprintf("legend overlaps lifeline %q", ll.NodeID))
			}
		}
		for _, ab := range sv.Activations {
			if lr.Overlaps(ab.Rect) {
				addIssue(IssueLegendOverlap, "legend", ab.NodeID, fmt.Sprintf("legend overlaps activation on %q", ab.NodeID))
			}
		}
	}

	// 7. Orthogonal edge checks, edge-through-box crossings, and edge-crossing count.
	edgePolylines := make([][]Point, len(sv.Edges))
	for edgeIdx, edge := range sv.Edges {
		for _, wp := range edge.Waypoints {
			if !IsSnapped(wp.X) || !IsSnapped(wp.Y) {
				addIssue(
					IssueUnsnapped,
					edge.ID,
					"",
					fmt.Sprintf("edge %q waypoint %+v is not snapped to %dpx grid", edge.ID, wp, GridSize),
				)
			}
		}
		if edge.LabelPos != nil && (!IsSnapped(edge.LabelPos.X) || !IsSnapped(edge.LabelPos.Y)) {
			addIssue(
				IssueUnsnapped,
				edge.ID,
				"",
				fmt.Sprintf("edge %q label_pos %+v is not snapped to %dpx grid", edge.ID, *edge.LabelPos, GridSize),
			)
		}

		poly := buildEdgePolyline(edge, nodeMap, containerMap, lifelineMap)
		edgePolylines[edgeIdx] = poly

		if len(poly) < 2 {
			continue
		}

		srcAncestors := ancestorSet(edge.Source, nodeMap, containerMap)
		dstAncestors := ancestorSet(edge.Target, nodeMap, containerMap)

		for s := 0; s < len(poly)-1; s++ {
			p1, p2 := poly[s], poly[s+1]
			if p1 == p2 {
				continue
			}
			if p1.X != p2.X && p1.Y != p2.Y {
				addIssue(
					IssueNonOrthogonal,
					edge.ID,
					"",
					fmt.Sprintf("edge %q segment %+v->%+v is diagonal/non-orthogonal", edge.ID, p1, p2),
				)
				continue
			}

			for _, n := range sv.Nodes {
				if n.LabelRect != nil && segmentIntersectsRectInterior(p1, p2, *n.LabelRect) {
					addIssue(
						IssueEdgeThroughBox,
						edge.ID,
						n.ID+"#label",
						fmt.Sprintf("edge %q segment %+v->%+v crosses through node %q label %+v",
							edge.ID, p1, p2, n.ID, *n.LabelRect),
					)
				}
				if n.ID == edge.Source || n.ID == edge.Target {
					continue
				}
				if segmentIntersectsRectInterior(p1, p2, n.Rect) {
					addIssue(
						IssueEdgeThroughBox,
						edge.ID,
						n.ID,
						fmt.Sprintf("edge %q segment %+v->%+v crosses through node %q %+v",
							edge.ID, p1, p2, n.ID, n.Rect),
					)
				}
			}

			for _, c := range sv.Containers {
				if c.ID == edge.Source || c.ID == edge.Target || srcAncestors[c.ID] || dstAncestors[c.ID] {
					continue
				}
				if segmentIntersectsRectInterior(p1, p2, c.Rect) {
					addIssue(
						IssueEdgeThroughBox,
						edge.ID,
						c.ID,
						fmt.Sprintf("edge %q segment %+v->%+v crosses through non-ancestor container %q %+v",
							edge.ID, p1, p2, c.ID, c.Rect),
					)
				}
			}

			for _, ll := range sv.Lifelines {
				if ll.NodeID == edge.Source || ll.NodeID == edge.Target {
					continue
				}
				if segmentIntersectsRectInterior(p1, p2, ll.HeaderRect) {
					addIssue(
						IssueEdgeThroughBox,
						edge.ID,
						ll.NodeID,
						fmt.Sprintf("edge %q crosses through lifeline header %q", edge.ID, ll.NodeID),
					)
				}
			}

			if sv.LegendRect != nil && segmentIntersectsRectInterior(p1, p2, *sv.LegendRect) {
				addIssue(
					IssueLegendOverlap,
					edge.ID,
					"legend",
					fmt.Sprintf("edge %q segment %+v->%+v crosses through legend", edge.ID, p1, p2),
				)
			}
		}
	}

	// Count pairwise crossings between distinct edges.
	for i := 0; i < len(edgePolylines); i++ {
		for j := i + 1; j < len(edgePolylines); j++ {
			report.EdgeCrossings += countPolylineCrossings(edgePolylines[i], edgePolylines[j])
		}
	}

	// Check sequence edge label collisions if LabelPos is populated.
	if sv.Type == "sequence" {
		const labelW, labelH = 120, 20
		var labelRects []struct {
			id   string
			rect Rect
		}
		for _, e := range sv.Edges {
			if e.LabelPos == nil {
				continue
			}
			lr := Rect{
				X: e.LabelPos.X - labelW/2,
				Y: e.LabelPos.Y - labelH/2,
				W: labelW,
				H: labelH,
			}
			for _, ll := range sv.Lifelines {
				if lr.Overlaps(ll.HeaderRect) {
					addIssue(
						IssueSequenceOverlap,
						e.ID,
						ll.NodeID,
						fmt.Sprintf("step label %q overlaps lifeline header %q", e.ID, ll.NodeID),
					)
				}
			}
			for _, prev := range labelRects {
				if lr.Overlaps(prev.rect) {
					addIssue(
						IssueSequenceOverlap,
						e.ID,
						prev.id,
						fmt.Sprintf("step label %q overlaps step label %q", e.ID, prev.id),
					)
				}
			}
			labelRects = append(labelRects, struct {
				id   string
				rect Rect
			}{id: e.ID, rect: lr})
		}
	}

	return report
}

func ancestorSet(id string, nodes map[string]PositionedNode, containers map[string]ContainerBox) map[string]bool {
	out := map[string]bool{}
	var parent string
	if n, ok := nodes[id]; ok {
		parent = n.Parent
	} else if c, ok := containers[id]; ok {
		parent = c.Parent
	}
	for parent != "" {
		if out[parent] {
			break
		}
		out[parent] = true
		c, ok := containers[parent]
		if !ok {
			break
		}
		parent = c.Parent
	}
	return out
}

func buildEdgePolyline(
	edge RoutedEdge,
	nodes map[string]PositionedNode,
	containers map[string]ContainerBox,
	lifelines map[string]Lifeline,
) []Point {
	var start, end Point
	var hasStart, hasEnd bool

	_, srcIsLifeline := lifelines[edge.Source]
	_, dstIsLifeline := lifelines[edge.Target]

	if !(srcIsLifeline && len(edge.Waypoints) >= 2) {
		if r, ok := lookupRect(edge.Source, nodes, containers, lifelines); ok {
			start = r.PortPoint(edge.ExitX, edge.ExitY)
			hasStart = true
		}
	}
	if !(dstIsLifeline && len(edge.Waypoints) >= 2) {
		if r, ok := lookupRect(edge.Target, nodes, containers, lifelines); ok {
			end = r.PortPoint(edge.EntryX, edge.EntryY)
			hasEnd = true
		}
	}

	pts := make([]Point, 0, len(edge.Waypoints)+2)
	if hasStart && (len(edge.Waypoints) == 0 || edge.Waypoints[0] != start) {
		pts = append(pts, start)
	}
	for _, wp := range edge.Waypoints {
		if len(pts) == 0 || pts[len(pts)-1] != wp {
			pts = append(pts, wp)
		}
	}
	if hasEnd && (len(pts) == 0 || pts[len(pts)-1] != end) {
		pts = append(pts, end)
	}
	return pts
}

func lookupRect(
	id string,
	nodes map[string]PositionedNode,
	containers map[string]ContainerBox,
	lifelines map[string]Lifeline,
) (Rect, bool) {
	if n, ok := nodes[id]; ok {
		return n.Rect, true
	}
	if c, ok := containers[id]; ok {
		return c.Rect, true
	}
	if ll, ok := lifelines[id]; ok {
		return ll.HeaderRect, true
	}
	return Rect{}, false
}

// segmentIntersectsRectInterior reports whether an axis-aligned segment p1->p2
// passes through the strict interior of rect r (boundary touches do not count).
func segmentIntersectsRectInterior(p1, p2 Point, r Rect) bool {
	if p1.Y == p2.Y {
		// Horizontal segment at y.
		y := p1.Y
		if y <= r.Y || y >= r.Bottom() {
			return false
		}
		minX, maxX := min(p1.X, p2.X), max(p1.X, p2.X)
		return maxX > r.X && minX < r.Right()
	}
	if p1.X == p2.X {
		// Vertical segment at x.
		x := p1.X
		if x <= r.X || x >= r.Right() {
			return false
		}
		minY, maxY := min(p1.Y, p2.Y), max(p1.Y, p2.Y)
		return maxY > r.Y && minY < r.Bottom()
	}
	return false
}

func countPolylineCrossings(a, b []Point) int {
	crossings := 0
	for i := 0; i < len(a)-1; i++ {
		if a[i] == a[i+1] {
			continue
		}
		for j := 0; j < len(b)-1; j++ {
			if b[j] == b[j+1] {
				continue
			}
			if segmentsCross(a[i], a[i+1], b[j], b[j+1]) {
				crossings++
			}
		}
	}
	return crossings
}

func segmentsCross(a1, a2, b1, b2 Point) bool {
	aHoriz := a1.Y == a2.Y
	bHoriz := b1.Y == b2.Y
	if aHoriz == bHoriz {
		return false
	}
	if !aHoriz {
		a1, a2, b1, b2 = b1, b2, a1, a2
	}
	// Now a1->a2 is horizontal and b1->b2 is vertical.
	aMinX, aMaxX := min(a1.X, a2.X), max(a1.X, a2.X)
	bMinY, bMaxY := min(b1.Y, b2.Y), max(b1.Y, b2.Y)
	return b1.X > aMinX && b1.X < aMaxX && a1.Y > bMinY && a1.Y < bMaxY
}
