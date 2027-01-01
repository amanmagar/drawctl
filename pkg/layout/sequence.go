package layout

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
)

const (
	seqLeftMargin     = 40
	seqTopMargin      = 40
	seqRightPad       = 40
	seqBottomPad      = 40
	seqHeaderW        = 160
	seqHeaderH        = 60
	seqColStep        = 280
	seqPhaseHeaderH   = 30
	seqPhaseTopPad    = 50
	seqPhaseBottomPad = 20
	seqPhaseGap       = 20
	seqStepGap        = 60
	seqSelfCallGap    = 90
	seqSelfCallLoopW  = 60
	seqSelfCallLoopH  = 40
	seqActivationW    = 20
)

var allowedSequenceKinds = map[string]bool{
	ir.KindSync:    true,
	ir.KindAsync:   true,
	ir.KindReturn:  true,
	ir.KindControl: true,
	ir.KindData:    true,
	ir.KindConfig:  true,
	ir.KindObserve: true,
}

type sequenceSolver struct{}

func init() {
	Register(ir.ViewSequence, sequenceSolver{})
}

type placedStep struct {
	step ir.Step
	idx  int
	y    int
}

type openActivation struct {
	nodeID    string
	startY    int
	endY      int
	stepStart int
	stepEnd   int
}

type pendingCall struct {
	caller string
	callee string
}

func (sequenceSolver) Solve(view ir.View, _ Options) (*geometry.SolvedView, error) {
	if len(view.Nodes) == 0 {
		return nil, fmt.Errorf("sequence view must declare at least one participant node")
	}
	if len(view.Steps) == 0 {
		return nil, fmt.Errorf("sequence view must contain at least one step")
	}

	nodeSet := make(map[string]ir.Node, len(view.Nodes))
	for _, n := range view.Nodes {
		if n.ID == "" {
			return nil, fmt.Errorf("sequence participant node id must not be empty")
		}
		if _, dup := nodeSet[n.ID]; dup {
			return nil, fmt.Errorf("duplicate sequence participant node id %q", n.ID)
		}
		nodeSet[n.ID] = n
	}

	for i, st := range view.Steps {
		if _, ok := nodeSet[st.From]; !ok {
			return nil, fmt.Errorf("step %d: unknown 'from' participant %q", i+1, st.From)
		}
		if _, ok := nodeSet[st.To]; !ok {
			return nil, fmt.Errorf("step %d: unknown 'to' participant %q", i+1, st.To)
		}
		if !allowedSequenceKinds[st.Kind] {
			return nil, fmt.Errorf("step %d: invalid kind %q", i+1, st.Kind)
		}
	}

	orderedSteps := slices.Clone(view.Steps)
	sort.SliceStable(orderedSteps, func(i, j int) bool {
		return orderedSteps[i].Order < orderedSteps[j].Order
	})

	sv := &geometry.SolvedView{
		Type:  ir.ViewSequence,
		Title: view.Title,
	}
	if sv.Title == "" {
		sv.Title = "Sequence Lifecycle"
	}

	// Build participant header boxes and vertical lifeline descriptors.
	headerBottom := seqTopMargin + seqHeaderH
	lifelines := make([]geometry.Lifeline, 0, len(view.Nodes))
	lifelineByID := make(map[string]geometry.Lifeline, len(view.Nodes))
	maxContentRight := seqLeftMargin + seqHeaderW

	for i, n := range view.Nodes {
		hx := seqLeftMargin + i*seqColStep
		headerRect := geometry.Rect{
			X: hx,
			Y: seqTopMargin,
			W: seqHeaderW,
			H: seqHeaderH,
		}
		centerX := hx + seqHeaderW/2
		ll := geometry.Lifeline{
			NodeID:     n.ID,
			Label:      n.Label,
			Sublabel:   n.Sublabel,
			Plane:      n.Plane,
			Role:       n.Role,
			Icon:       n.Icon,
			Provenance: slices.Clone(n.Provenance),
			HeaderRect: headerRect,
			X:          centerX,
			TopY:       headerBottom,
			BottomY:    headerBottom,
		}
		lifelines = append(lifelines, ll)
		lifelineByID[n.ID] = ll
		if headerRect.Right() > maxContentRight {
			maxContentRight = headerRect.Right()
		}
	}

	// Group contiguous steps by Phase and assign vertical Y positions snapped to 10.
	type phaseGroup struct {
		phase string
		steps []placedStep
		topY  int
		botY  int
	}

	var groups []phaseGroup
	for i, st := range orderedSteps {
		phase := strings.TrimSpace(st.Phase)
		if len(groups) == 0 || groups[len(groups)-1].phase != phase {
			groups = append(groups, phaseGroup{phase: phase})
		}
		groups[len(groups)-1].steps = append(groups[len(groups)-1].steps, placedStep{
			step: st,
			idx:  i,
		})
	}

	curY := headerBottom + 30
	hasSelfCallOnRightmost := false
	rightmostNodeID := view.Nodes[len(view.Nodes)-1].ID

	for gIdx := range groups {
		g := &groups[gIdx]
		if g.phase != "" {
			g.topY = curY
			curY += seqPhaseTopPad
		} else {
			curY += 20
			g.topY = curY
		}

		for sIdx := range g.steps {
			ps := &g.steps[sIdx]
			ps.y = curY
			if ps.step.From == ps.step.To {
				if ps.step.From == rightmostNodeID {
					hasSelfCallOnRightmost = true
				}
				curY += seqSelfCallGap
			} else {
				curY += seqStepGap
			}
		}

		lastStep := g.steps[len(g.steps)-1]
		lastStepBottom := lastStep.y + 10
		if lastStep.step.From == lastStep.step.To {
			lastStepBottom = lastStep.y + seqSelfCallLoopH
		}

		if g.phase != "" {
			g.botY = lastStepBottom + seqPhaseBottomPad
			curY = g.botY + seqPhaseGap
		} else {
			g.botY = lastStepBottom + 10
			curY = g.botY + 10
		}
	}

	if hasSelfCallOnRightmost {
		rightmostLL := lifelineByID[rightmostNodeID]
		// Ensure canvas and phase bands cover the right-side self-call loop and label.
		selfCallExtent := rightmostLL.X + seqSelfCallLoopW + 120
		if selfCallExtent > maxContentRight {
			maxContentRight = geometry.Snap(selfCallExtent)
		}
	}

	bandX := seqLeftMargin - 20
	bandW := geometry.Snap(maxContentRight - bandX + 20)
	if bandX < 10 {
		bandX = 10
	}

	for _, g := range groups {
		if g.phase == "" {
			continue
		}
		sv.PhaseBands = append(sv.PhaseBands, geometry.PhaseBand{
			Label: g.phase,
			Rect: geometry.Rect{
				X: bandX,
				Y: g.topY,
				W: bandW,
				H: geometry.Snap(g.botY - g.topY),
			},
		})
	}

	// Flatten placed steps, build RoutedEdges and ActivationBars.
	lastGroup := groups[len(groups)-1]
	lastStep := lastGroup.steps[len(lastGroup.steps)-1]
	contentBottom := lastGroup.botY
	if lastGroup.phase == "" {
		contentBottom = lastStep.y + 30
		if lastStep.step.From == lastStep.step.To {
			contentBottom = lastStep.y + seqSelfCallLoopH + 20
		}
	}
	lifelineBottom := geometry.Snap(contentBottom + 20)
	for i := range lifelines {
		lifelines[i].BottomY = lifelineBottom
	}
	sv.Lifelines = lifelines

	usedIDs := make(map[string]bool, len(nodeSet)+len(orderedSteps))
	for id := range nodeSet {
		usedIDs[id] = true
	}

	totalH := float64(lifelineBottom - seqTopMargin)
	if totalH <= 0 {
		totalH = 1
	}

	edges := make([]geometry.RoutedEdge, 0, len(orderedSteps))
	var activations []geometry.ActivationBar

	for _, g := range groups {
		openByNode := map[string]*openActivation{}
		var callStack []pendingCall

		flushNode := func(nodeID string) {
			oa, ok := openByNode[nodeID]
			if !ok {
				return
			}
			ll := lifelineByID[nodeID]
			h := geometry.Snap(oa.endY - oa.startY)
			if h < 20 {
				h = 20
			}
			activations = append(activations, geometry.ActivationBar{
				NodeID: nodeID,
				Rect: geometry.Rect{
					X: ll.X - seqActivationW/2,
					Y: oa.startY,
					W: seqActivationW,
					H: h,
				},
				StepStart: oa.stepStart,
				StepEnd:   oa.stepEnd,
			})
			delete(openByNode, nodeID)
		}

		ensureOpen := func(nodeID string, startY, endY, order int) {
			if oa, ok := openByNode[nodeID]; ok {
				if endY > oa.endY {
					oa.endY = endY
				}
				if order > oa.stepEnd {
					oa.stepEnd = order
				}
				return
			}
			openByNode[nodeID] = &openActivation{
				nodeID:    nodeID,
				startY:    startY,
				endY:      endY,
				stepStart: order,
				stepEnd:   order,
			}
		}

		for _, ps := range g.steps {
			st := ps.step
			stepNum := st.Order
			if stepNum <= 0 {
				stepNum = ps.idx + 1
			}

			srcLL := lifelineByID[st.From]
			dstLL := lifelineByID[st.To]
			selfCall := st.From == st.To

			edgeID := nextUniqueStepID(ps.idx+1, usedIDs)
			usedIDs[edgeID] = true

			endY := ps.y
			if selfCall {
				endY = ps.y + seqSelfCallLoopH
			}
			exitY := math.Round((float64(ps.y-seqTopMargin)/totalH)*10000) / 10000
			entryY := math.Round((float64(endY-seqTopMargin)/totalH)*10000) / 10000

			re := geometry.RoutedEdge{
				ID:       edgeID,
				Source:   st.From,
				Target:   st.To,
				Label:    st.Label,
				Protocol: st.Protocol,
				Kind:     st.Kind,
				Dashed:   st.Kind == ir.KindReturn || st.Kind == ir.KindAsync,
				SelfCall: selfCall,
				ExitX:    0.5,
				ExitY:    exitY,
				EntryX:   0.5,
				EntryY:   entryY,
			}

			if selfCall {
				re.Waypoints = []geometry.Point{
					{X: srcLL.X, Y: ps.y},
					{X: srcLL.X + seqSelfCallLoopW, Y: ps.y},
					{X: srcLL.X + seqSelfCallLoopW, Y: ps.y + seqSelfCallLoopH},
					{X: srcLL.X, Y: ps.y + seqSelfCallLoopH},
				}
				re.LabelPos = &geometry.Point{
					X: srcLL.X + seqSelfCallLoopW + 60,
					Y: ps.y + seqSelfCallLoopH/2,
				}
				ensureOpen(st.From, ps.y-10, ps.y+seqSelfCallLoopH+10, stepNum)
			} else {
				re.Waypoints = []geometry.Point{
					{X: srcLL.X, Y: ps.y},
					{X: dstLL.X, Y: ps.y},
				}
				re.LabelPos = &geometry.Point{
					X: geometry.Snap((srcLL.X + dstLL.X) / 2),
					Y: ps.y - 10,
				}

				switch st.Kind {
				case ir.KindReturn:
					ensureOpen(st.From, ps.y-10, ps.y+10, stepNum)
					ensureOpen(st.To, ps.y-10, ps.y+10, stepNum)
					// Close matching pending call if present.
					for k := len(callStack) - 1; k >= 0; k-- {
						if callStack[k].callee == st.From && callStack[k].caller == st.To {
							callStack = append(callStack[:k], callStack[k+1:]...)
							flushNode(st.From)
							break
						}
					}
				case ir.KindAsync, ir.KindObserve:
					ensureOpen(st.From, ps.y-10, ps.y+10, stepNum)
					if _, alreadyOpen := openByNode[st.To]; !alreadyOpen {
						ensureOpen(st.To, ps.y-10, ps.y+10, stepNum)
						flushNode(st.To)
					} else {
						ensureOpen(st.To, ps.y-10, ps.y+10, stepNum)
					}
				default:
					ensureOpen(st.From, ps.y-10, ps.y+10, stepNum)
					ensureOpen(st.To, ps.y-10, ps.y+10, stepNum)
					callStack = append(callStack, pendingCall{caller: st.From, callee: st.To})
				}
			}

			edges = append(edges, re)
		}

		// Flush remaining open activations in deterministic participant order.
		for _, ll := range lifelines {
			flushNode(ll.NodeID)
		}
	}

	sv.Edges = edges
	sv.Activations = activations

	maxRight := max(maxContentRight, bandX+bandW)
	maxBottom := lifelineBottom

	// Auto-generate Legend when 3+ distinct roles appear across participants.
	legendItems := BuildLegendItems(view.Nodes)
	if len(legendItems) >= 3 {
		sv.Legend = legendItems
		legendCols := min(len(legendItems), 4)
		legendRows := (len(legendItems) + legendCols - 1) / legendCols
		legendW := geometry.Snap(max(320, legendCols*140+40))
		legendH := geometry.Snap(30 + legendRows*30 + 10)
		legendRect := geometry.Rect{
			X: seqLeftMargin,
			Y: geometry.Snap(lifelineBottom + 30),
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

	sv.Width = geometry.Snap(maxRight + seqRightPad)
	sv.Height = geometry.Snap(maxBottom + seqBottomPad)
	return sv, nil
}

func nextUniqueStepID(seqIdx int, used map[string]bool) string {
	candidate := fmt.Sprintf("step_%d", seqIdx)
	if !used[candidate] {
		return candidate
	}
	for n := seqIdx; ; n++ {
		alt := fmt.Sprintf("seq_step_%d", n)
		if !used[alt] {
			return alt
		}
	}
}
