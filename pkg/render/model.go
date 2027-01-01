package render

import (
	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
)

// RenderOptions supplies repository provenance metadata stamped into rendered diagrams.
type RenderOptions struct {
	Repo   string
	Commit string
}

// DecodedWorkbook represents a parsed .drawio or .drawio.svg file for sync, check, or re-emission.
type DecodedWorkbook struct {
	Host     string           `json:"host,omitempty"`
	Metadata ir.Metadata      `json:"metadata,omitempty"`
	Diagrams []DecodedDiagram `json:"diagrams"`
}

// DecodedDiagram represents one <diagram> tab inside a DecodedWorkbook.
type DecodedDiagram struct {
	ID     string        `json:"id"`
	Name   string        `json:"name"`
	Width  int           `json:"width,omitempty"`
	Height int           `json:"height,omitempty"`
	Cells  []DecodedCell `json:"cells"`
}

// DecodedCell represents a vertex, edge, or root cell decoded from Draw.io XML.
type DecodedCell struct {
	ID        string            `json:"id"`
	Value     string            `json:"value,omitempty"`
	Style     string            `json:"style,omitempty"`
	Parent    string            `json:"parent,omitempty"`
	Source    string            `json:"source,omitempty"`
	Target    string            `json:"target,omitempty"`
	Vertex    bool              `json:"vertex,omitempty"`
	Edge      bool              `json:"edge,omitempty"`
	Geometry  *DecodedGeometry  `json:"geometry,omitempty"`
	Points    []geometry.Point  `json:"points,omitempty"`
	DataAttrs map[string]string `json:"data_attrs,omitempty"`
}

// DecodedGeometry mirrors Draw.io <mxGeometry> attributes.
type DecodedGeometry struct {
	X        float64         `json:"x"`
	Y        float64         `json:"y"`
	Width    float64         `json:"width"`
	Height   float64         `json:"height"`
	Relative bool            `json:"relative,omitempty"`
	Offset   *geometry.Point `json:"offset,omitempty"`
}
