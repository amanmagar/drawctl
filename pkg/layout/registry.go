package layout

import (
	"fmt"
	"slices"
	"sync"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
)

// Options tunes layout solver behavior (e.g. compact vs full detail).
type Options struct {
	Detail string
}

// Solver computes deterministic, grid-snapped geometry for one DiagramIR view.
type Solver interface {
	Solve(view ir.View, opts Options) (*geometry.SolvedView, error)
}

var (
	registryMu sync.RWMutex
	solvers    = map[string]Solver{}
)

// Register registers a layout Solver for a DiagramIR view type.
func Register(viewType string, s Solver) {
	registryMu.Lock()
	defer registryMu.Unlock()
	solvers[viewType] = s
}

// SolveView resolves the registered Solver for view.Type and computes geometry.
func SolveView(view ir.View, opts Options) (*geometry.SolvedView, error) {
	registryMu.RLock()
	s, ok := solvers[view.Type]
	registryMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("no layout solver registered for view type %q", view.Type)
	}
	sv, err := s.Solve(view, opts)
	if err != nil {
		return nil, fmt.Errorf("solve %s view %q: %w", view.Type, view.Title, err)
	}
	return sv, nil
}

// SolveWorkbook selects views by selectedTypes (or all doc.Views in order when empty),
// solves each view, and validates the resulting SolvedWorkbook with strict geometry checks.
func SolveWorkbook(doc *ir.DiagramIR, selectedTypes []string, opts Options) (*geometry.SolvedWorkbook, error) {
	if doc == nil {
		return nil, fmt.Errorf("diagram IR document is nil")
	}

	viewsToSolve, err := selectViews(doc.Views, selectedTypes)
	if err != nil {
		return nil, err
	}

	wb := &geometry.SolvedWorkbook{
		Metadata: doc.Metadata,
		Views:    make([]geometry.SolvedView, 0, len(viewsToSolve)),
	}
	for _, view := range viewsToSolve {
		sv, err := SolveView(view, opts)
		if err != nil {
			return nil, err
		}
		wb.Views = append(wb.Views, *sv)
	}

	if err := geometry.ValidateWorkbook(wb).Err(); err != nil {
		return nil, err
	}
	return wb, nil
}

func selectViews(views []ir.View, selectedTypes []string) ([]ir.View, error) {
	if len(selectedTypes) == 0 {
		return slices.Clone(views), nil
	}

	byType := make(map[string][]ir.View, len(views))
	for _, v := range views {
		byType[v.Type] = append(byType[v.Type], v)
	}

	selected := make([]ir.View, 0, len(selectedTypes))
	for _, t := range selectedTypes {
		matches, ok := byType[t]
		if !ok || len(matches) == 0 {
			return nil, fmt.Errorf("requested view type %q is not present in diagram IR", t)
		}
		selected = append(selected, matches...)
	}
	return selected, nil
}
