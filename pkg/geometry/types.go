package geometry

import (
	"math"

	"github.com/amanmagar/drawctl/pkg/ir"
)

// GridSize is the mandatory snap grid increment for all coordinates and dimensions.
const GridSize = 10

// Snap rounds v to the nearest multiple of GridSize (10).
func Snap(v int) int {
	if v >= 0 {
		return ((v + GridSize/2) / GridSize) * GridSize
	}
	return -(((-v + GridSize/2) / GridSize) * GridSize)
}

// IsSnapped reports whether v is a multiple of GridSize.
func IsSnapped(v int) bool {
	return v%GridSize == 0
}

// Point represents a 2D integer coordinate on the layout canvas.
type Point struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// Rect represents an axis-aligned bounding box on the layout canvas.
type Rect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// Right returns X + W.
func (r Rect) Right() int { return r.X + r.W }

// Bottom returns Y + H.
func (r Rect) Bottom() int { return r.Y + r.H }

// Center returns the center point of r (not necessarily snapped).
func (r Rect) Center() Point {
	return Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
}

// Overlaps reports whether r and other have overlapping strict interiors.
func (r Rect) Overlaps(other Rect) bool {
	return r.X < other.Right() &&
		other.X < r.Right() &&
		r.Y < other.Bottom() &&
		other.Y < r.Bottom()
}

// ContainsWithPadding reports whether inner lies strictly inside r with at least
// the specified top, side (left/right), and bottom padding.
func (r Rect) ContainsWithPadding(inner Rect, top, side, bottom int) bool {
	return inner.X >= r.X+side &&
		inner.Y >= r.Y+top &&
		inner.Right() <= r.Right()-side &&
		inner.Bottom() <= r.Bottom()-bottom
}

// PortPoint computes the grid-snapped attachment point on r for normalized port
// coordinates (px, py) in [0, 1].
func (r Rect) PortPoint(px, py float64) Point {
	x := r.X + int(math.Round(px*float64(r.W)))
	y := r.Y + int(math.Round(py*float64(r.H)))
	return Point{X: Snap(x), Y: Snap(y)}
}

// SolvedWorkbook holds all solved views ready for validation and rendering.
type SolvedWorkbook struct {
	Metadata ir.Metadata  `json:"metadata"`
	Views    []SolvedView `json:"views"`
}

// SolvedView holds the complete positioned geometry for a single diagram view.
type SolvedView struct {
	Type        string           `json:"type"`
	Title       string           `json:"title"`
	Width       int              `json:"width"`
	Height      int              `json:"height"`
	Containers  []ContainerBox   `json:"containers,omitempty"`
	Nodes       []PositionedNode `json:"nodes,omitempty"`
	Edges       []RoutedEdge     `json:"edges,omitempty"`
	Lifelines   []Lifeline       `json:"lifelines,omitempty"`
	Activations []ActivationBar  `json:"activations,omitempty"`
	PhaseBands  []PhaseBand      `json:"phase_bands,omitempty"`
	Legend      []LegendItem     `json:"legend,omitempty"`
	LegendRect  *Rect            `json:"legend_rect,omitempty"`
}

// ContainerBox represents a swimlane, trust boundary, VPC, subnet, or cluster box.
type ContainerBox struct {
	ID          string            `json:"id"`
	Label       string            `json:"label"`
	Sublabel    string            `json:"sublabel,omitempty"`
	Plane       string            `json:"plane"`
	Role        string            `json:"role,omitempty"`
	Icon        string            `json:"icon,omitempty"`
	NetworkZone string            `json:"network_zone,omitempty"`
	Provenance  []string          `json:"provenance,omitempty"`
	Parent      string            `json:"parent,omitempty"`
	Rect        Rect              `json:"rect"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

// PositionedNode represents a positioned leaf architectural node.
type PositionedNode struct {
	ID          string            `json:"id"`
	Label       string            `json:"label"`
	Sublabel    string            `json:"sublabel,omitempty"`
	Plane       string            `json:"plane"`
	Role        string            `json:"role,omitempty"`
	Icon        string            `json:"icon,omitempty"`
	NetworkZone string            `json:"network_zone,omitempty"`
	Provenance  []string          `json:"provenance,omitempty"`
	Parent      string            `json:"parent,omitempty"`
	Rect        Rect              `json:"rect"`
	LabelRect   *Rect             `json:"label_rect,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

// RoutedEdge represents an edge with distributed ports and orthogonal waypoints.
type RoutedEdge struct {
	ID        string  `json:"id"`
	Source    string  `json:"source"`
	Target    string  `json:"target"`
	Label     string  `json:"label,omitempty"`
	Protocol  string  `json:"protocol,omitempty"`
	Kind      string  `json:"kind"`
	Dashed    bool    `json:"dashed,omitempty"`
	SelfCall  bool    `json:"self_call,omitempty"`
	ExitX     float64 `json:"exit_x"`
	ExitY     float64 `json:"exit_y"`
	EntryX    float64 `json:"entry_x"`
	EntryY    float64 `json:"entry_y"`
	Waypoints []Point `json:"waypoints,omitempty"`
	LabelPos  *Point  `json:"label_pos,omitempty"`
}

// Lifeline represents a participant column in a sequence diagram.
type Lifeline struct {
	NodeID     string   `json:"node_id"`
	Label      string   `json:"label"`
	Sublabel   string   `json:"sublabel,omitempty"`
	Plane      string   `json:"plane"`
	Role       string   `json:"role,omitempty"`
	Icon       string   `json:"icon,omitempty"`
	Provenance []string `json:"provenance,omitempty"`
	HeaderRect Rect     `json:"header_rect"`
	X          int      `json:"x"`
	TopY       int      `json:"top_y"`
	BottomY    int      `json:"bottom_y"`
}

// ActivationBar represents an execution bar on a sequence lifeline.
type ActivationBar struct {
	NodeID    string `json:"node_id"`
	Rect      Rect   `json:"rect"`
	StepStart int    `json:"step_start"`
	StepEnd   int    `json:"step_end"`
}

// PhaseBand represents a lifecycle phase backdrop band in a sequence diagram.
type PhaseBand struct {
	Label string `json:"label"`
	Rect  Rect   `json:"rect"`
}

// LegendItem describes one semantic role swatch in the auto-generated legend.
type LegendItem struct {
	Role  string `json:"role"`
	Label string `json:"label"`
	Color string `json:"color"`
}
