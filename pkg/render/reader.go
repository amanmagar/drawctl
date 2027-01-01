package render

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/amanmagar/drawctl/pkg/geometry"
)

const maxInflateBytes = 64 << 20 // 64 MiB safety cap for compressed diagram payloads

// ReadDiagramFile reads a .drawio or .drawio.svg file from disk and decodes it into a DecodedWorkbook.
func ReadDiagramFile(path string) (*DecodedWorkbook, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read diagram file %q: %w", path, err)
	}
	return DecodeDiagramBytes(filepath.Base(path), data)
}

// DecodeDiagramBytes decodes raw bytes of an uncompressed .drawio, a .drawio.svg
// (via its root <svg content="..."> attribute), or a Draw.io Desktop compressed
// (base64 + raw deflate + URL-encoded) diagram into a DecodedWorkbook.
func DecodeDiagramBytes(name string, data []byte) (*DecodedWorkbook, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("diagram %q is empty", name)
	}

	root, err := findRootElement(trimmed)
	if err != nil {
		return nil, fmt.Errorf("parse XML root of %q: %w", name, err)
	}

	switch root.Name.Local {
	case "svg":
		return decodeDrawioSVG(name, trimmed)
	case "mxfile":
		return decodeMXFile(trimmed)
	case "mxGraphModel":
		diag, err := decodeMXGraphModel(trimmed, "tab_1", strings.TrimSuffix(name, filepath.Ext(name)))
		if err != nil {
			return nil, err
		}
		dw := &DecodedWorkbook{
			Host:     "drawctl",
			Diagrams: []DecodedDiagram{diag},
		}
		populateWorkbookMetadata(dw)
		return dw, nil
	default:
		return nil, fmt.Errorf("unsupported diagram root element <%s> in %q", root.Name.Local, name)
	}
}

func findRootElement(data []byte) (xml.StartElement, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			return xml.StartElement{}, err
		}
		if se, ok := tok.(xml.StartElement); ok {
			return se, nil
		}
	}
}

func decodeDrawioSVG(name string, data []byte) (*DecodedWorkbook, error) {
	root, err := findRootElement(data)
	if err != nil {
		return nil, fmt.Errorf("parse SVG root in %q: %w", name, err)
	}
	content := attrValue(root.Attr, "content")
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return nil, fmt.Errorf("svg %q is missing embedded Draw.io \"content\" attribute", name)
	}
	if strings.HasPrefix(trimmed, "&lt;") {
		trimmed = strings.TrimSpace(html.UnescapeString(trimmed))
	}
	return decodeMXFile([]byte(trimmed))
}

type rawMXFile struct {
	XMLName  xml.Name     `xml:"mxfile"`
	Host     string       `xml:"host,attr"`
	Diagrams []rawDiagram `xml:"diagram"`
}

type rawDiagram struct {
	ID      string `xml:"id,attr"`
	Name    string `xml:"name,attr"`
	Inner   string `xml:",innerxml"`
	Content string `xml:",chardata"`
}

func decodeMXFile(data []byte) (*DecodedWorkbook, error) {
	var mf rawMXFile
	if err := xml.Unmarshal(data, &mf); err != nil {
		return nil, fmt.Errorf("parse <mxfile>: %w", err)
	}
	if len(mf.Diagrams) == 0 {
		return nil, errors.New("<mxfile> contains no <diagram> elements")
	}

	dw := &DecodedWorkbook{
		Host:     mf.Host,
		Diagrams: make([]DecodedDiagram, 0, len(mf.Diagrams)),
	}

	for i, d := range mf.Diagrams {
		diagID := d.ID
		if diagID == "" {
			diagID = fmt.Sprintf("tab_%d", i+1)
		}
		diagName := d.Name
		if diagName == "" {
			diagName = diagID
		}

		modelXML, err := extractDiagramModelXML(d)
		if err != nil {
			return nil, fmt.Errorf("diagram %q (%s): %w", diagName, diagID, err)
		}

		diag, err := decodeMXGraphModel(modelXML, diagID, diagName)
		if err != nil {
			return nil, fmt.Errorf("diagram %q (%s): %w", diagName, diagID, err)
		}
		dw.Diagrams = append(dw.Diagrams, diag)
	}

	populateWorkbookMetadata(dw)
	return dw, nil
}

func extractDiagramModelXML(d rawDiagram) ([]byte, error) {
	innerTrimmed := strings.TrimSpace(d.Inner)
	if innerTrimmed == "" {
		return nil, errors.New("diagram payload is empty")
	}
	if strings.Contains(innerTrimmed, "<mxGraphModel") {
		return []byte(innerTrimmed), nil
	}

	// Compressed Draw.io Desktop payload: base64 -> raw deflate -> URL-unescape.
	encoded := strings.TrimSpace(d.Content)
	if encoded == "" {
		encoded = innerTrimmed
	}
	// Strip whitespace/newlines inside base64 payload.
	encoded = strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, encoded)

	rawDeflate, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		rawDeflate, err = base64.RawStdEncoding.DecodeString(encoded)
		if err != nil {
			return nil, fmt.Errorf("decode base64 diagram payload: %w", err)
		}
	}

	fr := flate.NewReader(bytes.NewReader(rawDeflate))
	defer fr.Close()

	inflated, err := io.ReadAll(io.LimitReader(fr, maxInflateBytes+1))
	if err != nil {
		return nil, fmt.Errorf("inflate raw deflate diagram payload: %w", err)
	}
	if len(inflated) > maxInflateBytes {
		return nil, errors.New("inflated diagram payload exceeds maximum allowed size")
	}

	inflatedStr := strings.TrimSpace(string(inflated))
	if strings.HasPrefix(inflatedStr, "<") {
		return []byte(inflatedStr), nil
	}

	unescaped, err := url.QueryUnescape(inflatedStr)
	if err != nil {
		return nil, fmt.Errorf("url-unescape diagram payload: %w", err)
	}
	unescaped = strings.TrimSpace(unescaped)
	if !strings.Contains(unescaped, "<mxGraphModel") {
		return nil, errors.New("decompressed diagram payload does not contain <mxGraphModel>")
	}
	return []byte(unescaped), nil
}

func decodeMXGraphModel(data []byte, diagID, diagName string) (DecodedDiagram, error) {
	diag := DecodedDiagram{
		ID:    diagID,
		Name:  diagName,
		Cells: []DecodedCell{},
	}

	dec := xml.NewDecoder(bytes.NewReader(data))
	inRoot := false
	foundModel := false

	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return DecodedDiagram{}, fmt.Errorf("parse <mxGraphModel>: %w", err)
		}

		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "mxGraphModel":
				foundModel = true
				if pw := attrValue(t.Attr, "pageWidth"); pw != "" {
					if v, convErr := strconv.Atoi(pw); convErr == nil {
						diag.Width = v
					}
				}
				if ph := attrValue(t.Attr, "pageHeight"); ph != "" {
					if v, convErr := strconv.Atoi(ph); convErr == nil {
						diag.Height = v
					}
				}
			case "root":
				inRoot = true
			case "mxCell":
				if inRoot {
					cell, err := parseMXCellElement(dec, t, nil)
					if err != nil {
						return DecodedDiagram{}, err
					}
					diag.Cells = append(diag.Cells, cell)
				}
			case "object", "UserObject":
				if inRoot {
					cell, err := parseObjectWrapperElement(dec, t)
					if err != nil {
						return DecodedDiagram{}, err
					}
					diag.Cells = append(diag.Cells, cell)
				}
			}
		case xml.EndElement:
			if t.Name.Local == "root" {
				inRoot = false
			}
		}
	}

	if !foundModel {
		return DecodedDiagram{}, errors.New("missing <mxGraphModel> element")
	}

	return diag, nil
}

func parseObjectWrapperElement(dec *xml.Decoder, start xml.StartElement) (DecodedCell, error) {
	wrapperID := attrValue(start.Attr, "id")
	wrapperLabel := attrValue(start.Attr, "label")
	dataAttrs := make(map[string]string)

	for _, a := range start.Attr {
		switch a.Name.Local {
		case "id", "label":
			continue
		default:
			dataAttrs[a.Name.Local] = a.Value
		}
	}

	var cell DecodedCell
	hasInnerCell := false

	for {
		tok, err := dec.Token()
		if err != nil {
			return DecodedCell{}, fmt.Errorf("parse <%s>: %w", start.Name.Local, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "mxCell" {
				parsed, err := parseMXCellElement(dec, t, dataAttrs)
				if err != nil {
					return DecodedCell{}, err
				}
				cell = parsed
				hasInnerCell = true
			} else {
				if err := dec.Skip(); err != nil {
					return DecodedCell{}, err
				}
			}
		case xml.EndElement:
			if t.Name.Local == start.Name.Local {
				if !hasInnerCell {
					cell.DataAttrs = dataAttrs
				}
				if wrapperID != "" {
					cell.ID = wrapperID
				}
				if wrapperLabel != "" || cell.Value == "" {
					cell.Value = wrapperLabel
				}
				if len(dataAttrs) > 0 {
					if cell.DataAttrs == nil {
						cell.DataAttrs = dataAttrs
					}
				}
				return cell, nil
			}
		}
	}
}

func parseMXCellElement(dec *xml.Decoder, start xml.StartElement, wrapperAttrs map[string]string) (DecodedCell, error) {
	cell := DecodedCell{
		ID:     attrValue(start.Attr, "id"),
		Value:  attrValue(start.Attr, "value"),
		Style:  attrValue(start.Attr, "style"),
		Parent: attrValue(start.Attr, "parent"),
		Source: attrValue(start.Attr, "source"),
		Target: attrValue(start.Attr, "target"),
		Vertex: attrValue(start.Attr, "vertex") == "1",
		Edge:   attrValue(start.Attr, "edge") == "1",
	}

	var dataAttrs map[string]string
	if len(wrapperAttrs) > 0 {
		dataAttrs = make(map[string]string, len(wrapperAttrs))
		for k, v := range wrapperAttrs {
			dataAttrs[k] = v
		}
	}
	for _, a := range start.Attr {
		if strings.HasPrefix(a.Name.Local, "data-") {
			if dataAttrs == nil {
				dataAttrs = make(map[string]string)
			}
			if _, exists := dataAttrs[a.Name.Local]; !exists {
				dataAttrs[a.Name.Local] = a.Value
			}
		}
	}
	if len(dataAttrs) > 0 {
		cell.DataAttrs = dataAttrs
	}

	for {
		tok, err := dec.Token()
		if err != nil {
			return DecodedCell{}, fmt.Errorf("parse <mxCell id=%q>: %w", cell.ID, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "mxGeometry" {
				geom, pts, err := parseMXGeometryElement(dec, t)
				if err != nil {
					return DecodedCell{}, err
				}
				cell.Geometry = geom
				if len(pts) > 0 {
					cell.Points = pts
				}
			} else {
				if err := dec.Skip(); err != nil {
					return DecodedCell{}, err
				}
			}
		case xml.EndElement:
			if t.Name.Local == "mxCell" {
				return cell, nil
			}
		}
	}
}

func parseMXGeometryElement(dec *xml.Decoder, start xml.StartElement) (*DecodedGeometry, []geometry.Point, error) {
	geom := &DecodedGeometry{
		Relative: attrValue(start.Attr, "relative") == "1",
	}
	if xStr := attrValue(start.Attr, "x"); xStr != "" {
		if v, err := strconv.ParseFloat(xStr, 64); err == nil {
			geom.X = v
		}
	}
	if yStr := attrValue(start.Attr, "y"); yStr != "" {
		if v, err := strconv.ParseFloat(yStr, 64); err == nil {
			geom.Y = v
		}
	}
	if wStr := attrValue(start.Attr, "width"); wStr != "" {
		if v, err := strconv.ParseFloat(wStr, 64); err == nil {
			geom.Width = v
		}
	}
	if hStr := attrValue(start.Attr, "height"); hStr != "" {
		if v, err := strconv.ParseFloat(hStr, 64); err == nil {
			geom.Height = v
		}
	}

	var pts []geometry.Point
	inPointsArray := false

	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, nil, fmt.Errorf("parse <mxGeometry>: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "Array":
				if attrValue(t.Attr, "as") == "points" {
					inPointsArray = true
				} else {
					if err := dec.Skip(); err != nil {
						return nil, nil, err
					}
				}
			case "mxPoint":
				if inPointsArray {
					px := parseRoundedIntAttr(t.Attr, "x")
					py := parseRoundedIntAttr(t.Attr, "y")
					pts = append(pts, geometry.Point{X: px, Y: py})
				} else if attrValue(t.Attr, "as") == "offset" {
					px := parseRoundedIntAttr(t.Attr, "x")
					py := parseRoundedIntAttr(t.Attr, "y")
					geom.Offset = &geometry.Point{X: px, Y: py}
				}
				if err := dec.Skip(); err != nil {
					return nil, nil, err
				}
			default:
				if err := dec.Skip(); err != nil {
					return nil, nil, err
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "Array":
				inPointsArray = false
			case "mxGeometry":
				return geom, pts, nil
			}
		}
	}
}

func populateWorkbookMetadata(dw *DecodedWorkbook) {
	if dw == nil {
		return
	}
	for _, diag := range dw.Diagrams {
		for _, c := range diag.Cells {
			if dw.Metadata.Repo == "" {
				if repo := c.DataAttrs["data-repo"]; repo != "" {
					dw.Metadata.Repo = repo
				}
			}
			if dw.Metadata.Commit == "" {
				if commit := c.DataAttrs["data-commit"]; commit != "" {
					dw.Metadata.Commit = commit
				}
			}
			if dw.Metadata.Repo != "" && dw.Metadata.Commit != "" {
				return
			}
		}
	}
}

func attrValue(attrs []xml.Attr, name string) string {
	for _, a := range attrs {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

func parseRoundedIntAttr(attrs []xml.Attr, name string) int {
	raw := attrValue(attrs, name)
	if raw == "" {
		return 0
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0
	}
	return int(math.Round(v))
}
