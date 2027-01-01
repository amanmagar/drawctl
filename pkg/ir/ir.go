package ir

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/amanmagar/drawctl/pkg/facts"
)

// SchemaV1 is the canonical schema identifier for Architecture IR documents.
const SchemaV1 = "drawctl/ir/v1"

// Supported view types.
const (
	ViewContext    = "context"
	ViewContainers = "containers"
	ViewSequence   = "sequence"
	ViewDeployment = "deployment"
)

// Supported architectural planes.
const (
	PlaneExternal      = "external"
	PlaneEdge          = "edge"
	PlaneControl       = "control"
	PlaneData          = "data"
	PlaneState         = "state"
	PlaneObservability = "observability"
)

// Supported edge and sequence step kinds.
const (
	KindData    = "data"
	KindControl = "control"
	KindAsync   = "async"
	KindConfig  = "config"
	KindObserve = "observe"
	KindSync    = "sync"
	KindReturn  = "return"
)

// Default readability caps.
const (
	DefaultMaxPrimaryNodes     = 16
	DefaultFullDeploymentNodes = 40
	DefaultMaxLifelines        = 12
	DefaultMaxSteps            = 40
)

var slugIDRegexp = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

var validViewTypes = map[string]bool{
	ViewContext:    true,
	ViewContainers: true,
	ViewSequence:   true,
	ViewDeployment: true,
}

var validPlanes = map[string]bool{
	PlaneExternal:      true,
	PlaneEdge:          true,
	PlaneControl:       true,
	PlaneData:          true,
	PlaneState:         true,
	PlaneObservability: true,
}

var validKinds = map[string]bool{
	KindData:    true,
	KindControl: true,
	KindAsync:   true,
	KindConfig:  true,
	KindObserve: true,
	KindSync:    true,
	KindReturn:  true,
}

// DiagramIR is the canonical semantic intermediate representation for drawctl diagrams.
type DiagramIR struct {
	Schema   string   `json:"schema"`
	Metadata Metadata `json:"metadata"`
	Views    []View   `json:"views"`
}

// Metadata identifies the repository, commit, and generation timestamp.
type Metadata struct {
	Title       string `json:"title,omitempty"`
	Repo        string `json:"repo,omitempty"`
	Commit      string `json:"commit,omitempty"`
	GeneratedAt string `json:"generated_at,omitempty"`
}

// View represents one architectural perspective (diagram tab).
type View struct {
	Type  string `json:"type"`
	Title string `json:"title,omitempty"`
	Nodes []Node `json:"nodes"`
	Edges []Edge `json:"edges"`
	Steps []Step `json:"steps"`
}

// Node represents a semantic architectural component, participant, or container.
type Node struct {
	ID          string            `json:"id"`
	Label       string            `json:"label"`
	Sublabel    string            `json:"sublabel,omitempty"`
	Role        string            `json:"role,omitempty"`
	Icon        string            `json:"icon,omitempty"`
	Plane       string            `json:"plane"`
	Parent      string            `json:"parent,omitempty"`
	NetworkZone string            `json:"network_zone,omitempty"`
	Provenance  []string          `json:"provenance,omitempty"`
	Metadata    map[string]string `json:"metadata,omitempty"`
}

// Edge represents a directed relationship between two nodes in non-sequence views.
type Edge struct {
	ID       string `json:"id"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	Label    string `json:"label,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	Kind     string `json:"kind"`
}

// Step represents an ordered interaction in a sequence view.
type Step struct {
	Order    int    `json:"order"`
	Phase    string `json:"phase,omitempty"`
	From     string `json:"from"`
	To       string `json:"to"`
	Label    string `json:"label,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	Kind     string `json:"kind"`
}

// ValidateOptions tunes readability caps during IR validation.
type ValidateOptions struct {
	MaxPrimaryNodes int
	MaxLifelines    int
	MaxSteps        int
	Detail          string
}

// Diagnostic describes a single actionable IR validation failure.
type Diagnostic struct {
	ViewIndex int    `json:"view_index"`
	ViewType  string `json:"view_type,omitempty"`
	ElementID string `json:"element_id,omitempty"`
	Field     string `json:"field,omitempty"`
	Reason    string `json:"reason"`
}

func (d Diagnostic) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "view[%d]", d.ViewIndex)
	if d.ViewType != "" {
		fmt.Fprintf(&b, "(%s)", d.ViewType)
	}
	if d.ElementID != "" {
		fmt.Fprintf(&b, " element %q", d.ElementID)
	}
	if d.Field != "" {
		fmt.Fprintf(&b, " field %q", d.Field)
	}
	fmt.Fprintf(&b, ": %s", d.Reason)
	return b.String()
}

// ValidationError collects all diagnostics found while validating a DiagramIR.
type ValidationError struct {
	Diagnostics []Diagnostic
}

func (e *ValidationError) Error() string {
	if len(e.Diagnostics) == 0 {
		return "ir validation failed"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "ir validation failed with %d error(s):\n", len(e.Diagnostics))
	for _, d := range e.Diagnostics {
		fmt.Fprintf(&b, "  - %s\n", d.String())
	}
	return strings.TrimRight(b.String(), "\n")
}

// DecodeJSON parses JSON bytes into a DiagramIR, returning an actionable error on failure.
func DecodeJSON(data []byte) (*DiagramIR, error) {
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, fmt.Errorf("empty IR JSON input")
	}
	var doc DiagramIR
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("decode IR JSON: %w", err)
	}
	return &doc, nil
}

// Validate validates doc against the drawctl/ir/v1 schema and semantic rules.
func Validate(doc *DiagramIR, opts ValidateOptions) error {
	return ValidateAgainstFacts(doc, nil, opts)
}

// ValidateAgainstFacts validates doc against schema rules and, when f is non-nil,
// verifies every provenance entry resolves to a real path in f.
func ValidateAgainstFacts(doc *DiagramIR, f *facts.RepoFacts, opts ValidateOptions) error {
	if doc == nil {
		return &ValidationError{
			Diagnostics: []Diagnostic{{
				ViewIndex: -1,
				Field:     "document",
				Reason:    "diagram IR document is nil",
			}},
		}
	}

	var diags []Diagnostic
	if doc.Schema != SchemaV1 {
		diags = append(diags, Diagnostic{
			ViewIndex: -1,
			Field:     "schema",
			Reason:    fmt.Sprintf("must be %q, got %q", SchemaV1, doc.Schema),
		})
	}
	if len(doc.Views) == 0 {
		diags = append(diags, Diagnostic{
			ViewIndex: -1,
			Field:     "views",
			Reason:    "must contain at least one view",
		})
	}

	for idx, view := range doc.Views {
		diags = append(diags, validateView(idx, view, f, opts)...)
	}

	if len(diags) > 0 {
		return &ValidationError{Diagnostics: diags}
	}
	return nil
}

func validateView(viewIdx int, view View, f *facts.RepoFacts, opts ValidateOptions) []Diagnostic {
	var diags []Diagnostic
	vt := view.Type
	if !validViewTypes[vt] {
		diags = append(diags, Diagnostic{
			ViewIndex: viewIdx,
			ViewType:  vt,
			Field:     "type",
			Reason:    fmt.Sprintf("invalid view type %q; allowed: context, containers, sequence, deployment", vt),
		})
	}

	if len(view.Nodes) == 0 {
		diags = append(diags, Diagnostic{
			ViewIndex: viewIdx,
			ViewType:  vt,
			Field:     "nodes",
			Reason:    "view must contain at least 1 node",
		})
		return diags
	}

	nodeMap := make(map[string]Node, len(view.Nodes))
	parentUsed := make(map[string]bool)

	for _, n := range view.Nodes {
		if n.ID == "" {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				Field:     "nodes.id",
				Reason:    "node id must not be empty",
			})
			continue
		}
		if n.ID == "0" || n.ID == "1" {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				ElementID: n.ID,
				Field:     "id",
				Reason:    "reserved Draw.io id \"0\" or \"1\" is not allowed",
			})
		} else if !slugIDRegexp.MatchString(n.ID) {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				ElementID: n.ID,
				Field:     "id",
				Reason:    "must match lowercase slug ^[a-z][a-z0-9_-]*$",
			})
		}

		if _, exists := nodeMap[n.ID]; exists {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				ElementID: n.ID,
				Field:     "id",
				Reason:    "duplicate node id within view",
			})
		} else {
			nodeMap[n.ID] = n
		}

		if strings.TrimSpace(n.Label) == "" {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				ElementID: n.ID,
				Field:     "label",
				Reason:    "node label must not be empty",
			})
		}

		if !validPlanes[n.Plane] {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				ElementID: n.ID,
				Field:     "plane",
				Reason:    fmt.Sprintf("invalid plane %q; allowed: external, edge, control, data, state, observability", n.Plane),
			})
		}

		if n.Parent != "" {
			parentUsed[n.Parent] = true
		}

		isExternal := n.Plane == PlaneExternal || strings.EqualFold(n.Role, "external")
		if !isExternal && len(n.Provenance) == 0 {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				ElementID: n.ID,
				Field:     "provenance",
				Reason:    "non-external node must specify at least one repo-relative provenance path",
			})
		}

		for _, rawProv := range n.Provenance {
			norm, err := facts.NormalizeRelPath(facts.StripLineSuffix(rawProv))
			if err != nil {
				diags = append(diags, Diagnostic{
					ViewIndex: viewIdx,
					ViewType:  vt,
					ElementID: n.ID,
					Field:     "provenance",
					Reason:    fmt.Sprintf("invalid provenance path %q: %v", rawProv, err),
				})
				continue
			}
			if f != nil && !f.HasPath(rawProv) && !f.HasPath(norm) {
				diags = append(diags, Diagnostic{
					ViewIndex: viewIdx,
					ViewType:  vt,
					ElementID: n.ID,
					Field:     "provenance",
					Reason:    fmt.Sprintf("provenance path %q does not match any path in RepoFacts", rawProv),
				})
			}
		}
	}

	// Validate parent references and detect parent cycles.
	for _, n := range view.Nodes {
		if n.Parent == "" {
			continue
		}
		if n.Parent == n.ID {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				ElementID: n.ID,
				Field:     "parent",
				Reason:    "node cannot reference itself as parent",
			})
			continue
		}
		if _, exists := nodeMap[n.Parent]; !exists {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				ElementID: n.ID,
				Field:     "parent",
				Reason:    fmt.Sprintf("parent %q does not exist in view nodes", n.Parent),
			})
			continue
		}
		if hasParentCycle(n.ID, nodeMap) {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				ElementID: n.ID,
				Field:     "parent",
				Reason:    "parent hierarchy contains a cycle",
			})
		}
	}

	// Validate edges.
	edgeIDs := make(map[string]bool, len(view.Edges))
	for _, e := range view.Edges {
		if e.ID == "" {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				Field:     "edges.id",
				Reason:    "edge id must not be empty",
			})
		} else if e.ID == "0" || e.ID == "1" {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				ElementID: e.ID,
				Field:     "edges.id",
				Reason:    "reserved Draw.io id \"0\" or \"1\" is not allowed",
			})
		} else {
			if edgeIDs[e.ID] {
				diags = append(diags, Diagnostic{
					ViewIndex: viewIdx,
					ViewType:  vt,
					ElementID: e.ID,
					Field:     "edges.id",
					Reason:    "duplicate edge id within view",
				})
			}
			if _, collides := nodeMap[e.ID]; collides {
				diags = append(diags, Diagnostic{
					ViewIndex: viewIdx,
					ViewType:  vt,
					ElementID: e.ID,
					Field:     "edges.id",
					Reason:    "edge id collides with a node id in the same view",
				})
			}
			edgeIDs[e.ID] = true
		}

		if _, ok := nodeMap[e.Source]; !ok {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				ElementID: e.ID,
				Field:     "source",
				Reason:    fmt.Sprintf("edge source %q does not exist in view nodes", e.Source),
			})
		}
		if _, ok := nodeMap[e.Target]; !ok {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				ElementID: e.ID,
				Field:     "target",
				Reason:    fmt.Sprintf("edge target %q does not exist in view nodes", e.Target),
			})
		}
		if !validKinds[e.Kind] {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				ElementID: e.ID,
				Field:     "kind",
				Reason:    fmt.Sprintf("invalid edge kind %q; allowed: data, control, async, config, observe, sync, return", e.Kind),
			})
		}
	}

	// Validate sequence steps and readability caps.
	if vt == ViewSequence {
		maxLifelines := opts.MaxLifelines
		if maxLifelines <= 0 {
			maxLifelines = DefaultMaxLifelines
		}
		maxSteps := opts.MaxSteps
		if maxSteps <= 0 {
			maxSteps = DefaultMaxSteps
		}
		if len(view.Nodes) > maxLifelines {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				Field:     "nodes",
				Reason:    fmt.Sprintf("sequence view has %d lifelines, exceeding cap %d", len(view.Nodes), maxLifelines),
			})
		}
		if len(view.Steps) > maxSteps {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				Field:     "steps",
				Reason:    fmt.Sprintf("sequence view has %d steps, exceeding cap %d", len(view.Steps), maxSteps),
			})
		}
		for i, st := range view.Steps {
			stepRef := fmt.Sprintf("step_%d", i+1)
			if _, ok := nodeMap[st.From]; !ok {
				diags = append(diags, Diagnostic{
					ViewIndex: viewIdx,
					ViewType:  vt,
					ElementID: stepRef,
					Field:     "from",
					Reason:    fmt.Sprintf("step from %q does not exist in view nodes", st.From),
				})
			}
			if _, ok := nodeMap[st.To]; !ok {
				diags = append(diags, Diagnostic{
					ViewIndex: viewIdx,
					ViewType:  vt,
					ElementID: stepRef,
					Field:     "to",
					Reason:    fmt.Sprintf("step to %q does not exist in view nodes", st.To),
				})
			}
			if !validKinds[st.Kind] {
				diags = append(diags, Diagnostic{
					ViewIndex: viewIdx,
					ViewType:  vt,
					ElementID: stepRef,
					Field:     "kind",
					Reason:    fmt.Sprintf("invalid step kind %q; allowed: data, control, async, config, observe, sync, return", st.Kind),
				})
			}
		}
	} else {
		maxPrimary := opts.MaxPrimaryNodes
		if maxPrimary <= 0 {
			if vt == ViewDeployment && strings.EqualFold(opts.Detail, "full") {
				maxPrimary = DefaultFullDeploymentNodes
			} else {
				maxPrimary = DefaultMaxPrimaryNodes
			}
		}
		primaryCount := 0
		for _, n := range view.Nodes {
			if parentUsed[n.ID] {
				continue
			}
			primaryCount++
		}
		if primaryCount > maxPrimary {
			diags = append(diags, Diagnostic{
				ViewIndex: viewIdx,
				ViewType:  vt,
				Field:     "nodes",
				Reason:    fmt.Sprintf("view has %d primary nodes, exceeding cap %d", primaryCount, maxPrimary),
			})
		}
	}

	return diags
}

func hasParentCycle(startID string, nodeMap map[string]Node) bool {
	visited := map[string]bool{startID: true}
	curr := nodeMap[startID].Parent
	for curr != "" {
		if visited[curr] {
			return true
		}
		visited[curr] = true
		next, ok := nodeMap[curr]
		if !ok {
			return false
		}
		curr = next.Parent
	}
	return false
}
