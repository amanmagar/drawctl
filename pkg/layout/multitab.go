package layout

import (
	"fmt"
	"strings"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
)

const (
	defaultMultiPanelPadding      = 20
	defaultMultiPanelGap          = 40
	defaultMultiPanelHeaderHeight = 40
)

// TabDescriptor describes a single ordered diagram tab inside a SolvedWorkbook.
type TabDescriptor struct {
	Index  int    `json:"index"`
	ID     string `json:"id"`
	Type   string `json:"type"`
	Title  string `json:"title"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// PanelStackOptions configures multi-panel vertical stacking for combined SVG output.
type PanelStackOptions struct {
	Padding      int
	PanelGap     int
	HeaderHeight int
}

// PanelFrame describes the positioned bounding frame and content offset for one
// view panel inside a stacked multi-view SVG canvas.
type PanelFrame struct {
	ViewIndex   int           `json:"view_index"`
	Type        string        `json:"type"`
	Title       string        `json:"title"`
	OffsetX     int           `json:"offset_x"`
	OffsetY     int           `json:"offset_y"`
	PanelRect   geometry.Rect `json:"panel_rect"`
	ContentRect geometry.Rect `json:"content_rect"`
}

// StackedWorkbookLayout holds the total canvas dimensions and ordered panel frames
// for rendering a SolvedWorkbook into a multi-panel SVG.
type StackedWorkbookLayout struct {
	TotalWidth  int          `json:"total_width"`
	TotalHeight int          `json:"total_height"`
	Panels      []PanelFrame `json:"panels"`
}

// NormalizeViewTypes trims view type names, drops empty entries, and removes
// duplicates while preserving the caller's requested tab order.
func NormalizeViewTypes(selectedTypes []string) []string {
	if len(selectedTypes) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(selectedTypes))
	out := make([]string, 0, len(selectedTypes))
	for _, raw := range selectedTypes {
		t := strings.TrimSpace(raw)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// AssembleWorkbook normalizes selectedTypes, solves each selected DiagramIR view
// in order, and validates the complete multi-tab SolvedWorkbook.
func AssembleWorkbook(doc *ir.DiagramIR, selectedTypes []string, opts Options) (*geometry.SolvedWorkbook, error) {
	if doc == nil {
		return nil, fmt.Errorf("diagram IR document is nil")
	}
	normalized := NormalizeViewTypes(selectedTypes)
	return SolveWorkbook(doc, normalized, opts)
}

// TabDescriptors returns ordered tab metadata matching Draw.io <diagram> tabs.
func TabDescriptors(wb *geometry.SolvedWorkbook) []TabDescriptor {
	if wb == nil || len(wb.Views) == 0 {
		return []TabDescriptor{}
	}
	tabs := make([]TabDescriptor, 0, len(wb.Views))
	for i, sv := range wb.Views {
		id := fmt.Sprintf("%s_%d", sv.Type, i+1)
		if sv.Type == "" {
			id = fmt.Sprintf("view_%d", i+1)
		}
		title := sv.Title
		if title == "" {
			title = sv.Type
		}
		tabs = append(tabs, TabDescriptor{
			Index:  i,
			ID:     id,
			Type:   sv.Type,
			Title:  title,
			Width:  sv.Width,
			Height: sv.Height,
		})
	}
	return tabs
}

// ComputePanelStack computes grid-snapped, non-overlapping panel frames and vertical
// offsets for rendering single- or multi-view workbooks as stacked SVG panels.
func ComputePanelStack(wb *geometry.SolvedWorkbook, opts PanelStackOptions) (*StackedWorkbookLayout, error) {
	if wb == nil {
		return nil, fmt.Errorf("solved workbook is nil")
	}
	if len(wb.Views) == 0 {
		return &StackedWorkbookLayout{
			Panels: []PanelFrame{},
		}, nil
	}

	resolved := resolvePanelStackOptions(len(wb.Views), opts)
	maxContentW := 0
	for _, sv := range wb.Views {
		w := geometry.Snap(max(sv.Width, 100))
		if w > maxContentW {
			maxContentW = w
		}
	}

	panels := make([]PanelFrame, 0, len(wb.Views))
	curY := resolved.Padding
	maxRight := resolved.Padding + maxContentW

	for i, sv := range wb.Views {
		contentW := geometry.Snap(max(sv.Width, 100))
		contentH := geometry.Snap(max(sv.Height, 100))
		panelW := maxContentW
		panelH := geometry.Snap(resolved.HeaderHeight + contentH)

		title := sv.Title
		if title == "" {
			title = sv.Type
		}

		offsetX := resolved.Padding
		offsetY := geometry.Snap(curY + resolved.HeaderHeight)
		panelRect := geometry.Rect{
			X: resolved.Padding,
			Y: curY,
			W: panelW,
			H: panelH,
		}
		contentRect := geometry.Rect{
			X: offsetX,
			Y: offsetY,
			W: contentW,
			H: contentH,
		}

		panels = append(panels, PanelFrame{
			ViewIndex:   i,
			Type:        sv.Type,
			Title:       title,
			OffsetX:     offsetX,
			OffsetY:     offsetY,
			PanelRect:   panelRect,
			ContentRect: contentRect,
		})

		curY = geometry.Snap(panelRect.Bottom() + resolved.PanelGap)
	}

	lastBottom := panels[len(panels)-1].PanelRect.Bottom()
	totalW := geometry.Snap(maxRight + resolved.Padding)
	totalH := geometry.Snap(lastBottom + resolved.Padding)

	return &StackedWorkbookLayout{
		TotalWidth:  totalW,
		TotalHeight: totalH,
		Panels:      panels,
	}, nil
}

func resolvePanelStackOptions(viewCount int, opts PanelStackOptions) PanelStackOptions {
	if viewCount <= 1 {
		return PanelStackOptions{
			Padding:      geometry.Snap(max(opts.Padding, 0)),
			PanelGap:     geometry.Snap(max(opts.PanelGap, 0)),
			HeaderHeight: geometry.Snap(max(opts.HeaderHeight, 0)),
		}
	}

	pad := opts.Padding
	if pad <= 0 {
		pad = defaultMultiPanelPadding
	}
	gap := opts.PanelGap
	if gap <= 0 {
		gap = defaultMultiPanelGap
	}
	header := opts.HeaderHeight
	if header <= 0 {
		header = defaultMultiPanelHeaderHeight
	}
	return PanelStackOptions{
		Padding:      geometry.Snap(pad),
		PanelGap:     geometry.Snap(gap),
		HeaderHeight: geometry.Snap(header),
	}
}
