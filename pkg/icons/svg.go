package icons

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"strings"

	"github.com/amanmagar/drawctl/pkg/geometry"
)

const svgFontFamily = "-apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif"

// InlineDataURI builds a compact self-contained Draw.io-safe data URI
// representing a crisp 60x60 cloud/IaC icon tile.
// Note: Draw.io parses style strings by splitting on ';', so the MIME prefix
// must use "data:image/svg+xml," (with no ";base64" separator).
func InlineDataURI(bgHex, glyph string) string {
	var buf bytes.Buffer
	buf.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 60 60" width="60" height="60">`)
	fmt.Fprintf(&buf, `<rect x="0" y="0" width="60" height="60" rx="8" ry="8" fill="%s"/>`, bgHex)
	buf.WriteString(`<g fill="none" stroke="#ffffff" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round">`)
	buf.WriteString(glyphInnerSVG(glyph))
	buf.WriteString(`</g></svg>`)
	return "data:image/svg+xml," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// RenderSVGLeafIcon renders a pure-Go vector cloud/IaC service icon tile inside r.
func RenderSVGLeafIcon(buf *bytes.Buffer, r geometry.Rect, spec IconSpec, opAttr string) {
	fill := spec.FillColor
	if fill == "" {
		fill = "#232F3E"
	}
	scaleX := float64(r.W) / 60.0
	scaleY := float64(r.H) / 60.0

	fmt.Fprintf(buf, `  <g transform="translate(%d,%d) scale(%.4f,%.4f)"%s>`+"\n", r.X, r.Y, scaleX, scaleY, opAttr)
	if spec.Provider == "k8s" && spec.Glyph == "k8s" {
		// Signature Kubernetes heptagonal-style rounded badge.
		fmt.Fprintf(buf, `    <polygon points="30,2 53,13 58,38 43,57 17,57 2,38 7,13" fill="%s" stroke="#ffffff" stroke-width="2"/>`+"\n", xmlEsc(fill))
	} else {
		fmt.Fprintf(buf, `    <rect x="0" y="0" width="60" height="60" rx="8" ry="8" fill="%s"/>`+"\n", xmlEsc(fill))
	}
	buf.WriteString(`    <g fill="none" stroke="#ffffff" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round">`)
	buf.WriteString(glyphInnerSVG(spec.Glyph))
	buf.WriteString("</g>\n  </g>\n")
}

// RenderSVGGroupFrame renders an official-style corner-badged cloud group frame with
// a left-aligned top title inside r.
func RenderSVGGroupFrame(buf *bytes.Buffer, r geometry.Rect, spec IconSpec, title string, opAttr string) {
	stroke := spec.StrokeColor
	if stroke == "" {
		stroke = "#232F3E"
	}
	fill := spec.GroupFillColor
	if fill == "" {
		fill = "none"
	}
	fontColor := spec.FontColor
	if fontColor == "" {
		fontColor = stroke
	}
	dashAttr := ""
	if spec.GroupDashed {
		dashAttr = ` stroke-dasharray="6,4"`
	}

	fmt.Fprintf(
		buf,
		`  <rect x="%d" y="%d" width="%d" height="%d" rx="4" ry="4" fill="%s" stroke="%s" stroke-width="1.6"%s%s/>`+"\n",
		r.X, r.Y, r.W, r.H, xmlEsc(fill), xmlEsc(stroke), dashAttr, opAttr,
	)

	// 24x24 corner badge at top-left matching AWS4/Azure/K8s group styling.
	fmt.Fprintf(
		buf,
		`  <g transform="translate(%d,%d) scale(0.4,0.4)"%s>`+"\n",
		r.X, r.Y, opAttr,
	)
	fmt.Fprintf(buf, `    <rect x="0" y="0" width="60" height="60" rx="4" ry="4" fill="%s"/>`+"\n", xmlEsc(stroke))
	buf.WriteString(`    <g fill="none" stroke="#ffffff" stroke-width="3.5" stroke-linecap="round" stroke-linejoin="round">`)
	buf.WriteString(glyphInnerSVG(spec.Glyph))
	buf.WriteString("</g>\n  </g>\n")

	if strings.TrimSpace(title) != "" {
		fmt.Fprintf(
			buf,
			`  <text x="%d" y="%d" font-family="%s" font-size="12" font-weight="700" fill="%s"%s>%s</text>`+"\n",
			r.X+32, r.Y+17, svgFontFamily, xmlEsc(fontColor), opAttr, xmlEsc(title),
		)
	}
}

func glyphInnerSVG(glyph string) string {
	switch glyph {
	case "eks", "k8s":
		// Hexagon cluster with central hub spokes.
		return `<polygon points="30,11 46,20 46,40 30,49 14,40 14,20"/>` +
			`<circle cx="30" cy="30" r="6" fill="#ffffff" stroke="none"/>` +
			`<line x1="30" y1="11" x2="30" y2="24"/><line x1="46" y1="20" x2="35" y2="27"/>` +
			`<line x1="46" y1="40" x2="35" y2="33"/><line x1="30" y1="49" x2="30" y2="36"/>` +
			`<line x1="14" y1="40" x2="25" y2="33"/><line x1="14" y1="20" x2="25" y2="27"/>`
	case "compute":
		// CPU chip with pins.
		return `<rect x="18" y="18" width="24" height="24" rx="2"/>` +
			`<rect x="24" y="24" width="12" height="12" rx="1"/>` +
			`<line x1="24" y1="11" x2="24" y2="18"/><line x1="30" y1="11" x2="30" y2="18"/><line x1="36" y1="11" x2="36" y2="18"/>` +
			`<line x1="24" y1="42" x2="24" y2="49"/><line x1="30" y1="42" x2="30" y2="49"/><line x1="36" y1="42" x2="36" y2="49"/>` +
			`<line x1="11" y1="24" x2="18" y2="24"/><line x1="11" y1="30" x2="18" y2="30"/><line x1="11" y1="36" x2="18" y2="36"/>` +
			`<line x1="42" y1="24" x2="49" y2="24"/><line x1="42" y1="30" x2="49" y2="30"/><line x1="42" y1="36" x2="49" y2="36"/>`
	case "asg":
		// Scaling arrows around node boxes.
		return `<rect x="21" y="21" width="18" height="18" rx="2"/>` +
			`<polyline points="12,18 12,12 18,12"/><line x1="12" y1="12" x2="20" y2="20"/>` +
			`<polyline points="42,12 48,12 48,18"/><line x1="48" y1="12" x2="40" y2="20"/>` +
			`<polyline points="48,42 48,48 42,48"/><line x1="48" y1="48" x2="40" y2="40"/>` +
			`<polyline points="18,48 12,48 12,42"/><line x1="12" y1="48" x2="20" y2="40"/>`
	case "container":
		// Stacked container cubes.
		return `<rect x="14" y="28" width="14" height="14" rx="1"/>` +
			`<rect x="32" y="28" width="14" height="14" rx="1"/>` +
			`<rect x="23" y="14" width="14" height="14" rx="1"/>` +
			`<line x1="11" y1="46" x2="49" y2="46"/>`
	case "lambda":
		// Lambda symbol.
		return `<path d="M18,46 L29,24 L37,46 L45,46" stroke-width="3.2"/>` +
			`<path d="M21,15 L26,15 L36,45" stroke-width="3.2"/>`
	case "iam":
		// Shield + key/user badge.
		return `<path d="M30,10 L46,16 L46,30 C46,40 39,46 30,50 C21,46 14,40 14,30 L14,16 Z"/>` +
			`<circle cx="30" cy="25" r="4.5"/>` +
			`<path d="M21,39 C22,33 38,33 39,39"/>`
	case "kms":
		// Key silhouette.
		return `<circle cx="22" cy="30" r="8"/>` +
			`<circle cx="22" cy="30" r="2.5" fill="#ffffff" stroke="none"/>` +
			`<line x1="30" y1="30" x2="49" y2="30"/>` +
			`<line x1="41" y1="30" x2="41" y2="38"/><line x1="47" y1="30" x2="47" y2="36"/>`
	case "shield":
		// Security shield + lock.
		return `<path d="M30,10 L46,16 L46,30 C46,40 39,46 30,50 C21,46 14,40 14,30 L14,16 Z"/>` +
			`<rect x="24" y="29" width="12" height="10" rx="1.5"/>` +
			`<path d="M26,29 L26,25 C26,22 34,22 34,25 L34,29"/>`
	case "vpc":
		// Cloud + lock/perimeter.
		return `<path d="M18,40 L43,40 C48,40 50,34 46,30 C46,22 37,19 32,23 C28,16 17,18 17,27 C11,29 12,40 18,40 Z"/>` +
			`<line x1="25" y1="45" x2="35" y2="45"/>`
	case "subnet_pub", "subnet_priv":
		// Padlock frame.
		return `<rect x="17" y="27" width="26" height="20" rx="3"/>` +
			`<path d="M22,27 L22,20 C22,13 38,13 38,20 L38,27"/>` +
			`<circle cx="30" cy="37" r="2.5" fill="#ffffff" stroke="none"/>`
	case "lb":
		// Load balancer fan-out.
		return `<circle cx="17" cy="30" r="5"/>` +
			`<circle cx="43" cy="17" r="4"/>` +
			`<circle cx="43" cy="30" r="4"/>` +
			`<circle cx="43" cy="43" r="4"/>` +
			`<line x1="22" y1="30" x2="39" y2="17"/>` +
			`<line x1="22" y1="30" x2="39" y2="30"/>` +
			`<line x1="22" y1="30" x2="39" y2="43"/>`
	case "gateway":
		// Bi-directional portal arrows.
		return `<rect x="24" y="13" width="12" height="34" rx="2"/>` +
			`<polyline points="16,24 10,30 16,36"/><line x1="10" y1="30" x2="24" y2="30"/>` +
			`<polyline points="44,24 50,30 44,36"/><line x1="36" y1="30" x2="50" y2="30"/>`
	case "dns":
		// Globe meridian.
		return `<circle cx="30" cy="30" r="18"/>` +
			`<ellipse cx="30" cy="30" rx="8" ry="18"/>` +
			`<line x1="12" y1="30" x2="48" y2="30"/>` +
			`<line x1="15" y1="21" x2="45" y2="21"/>` +
			`<line x1="15" y1="39" x2="45" y2="39"/>`
	case "cdn":
		// Edge wave globe.
		return `<circle cx="30" cy="30" r="16"/>` +
			`<path d="M18,22 Q30,30 42,22"/><path d="M18,38 Q30,30 42,38"/>` +
			`<line x1="30" y1="14" x2="30" y2="46"/>`
	case "queue":
		// Horizontal message queue bars.
		return `<rect x="11" y="20" width="38" height="20" rx="2"/>` +
			`<line x1="20" y1="20" x2="20" y2="40"/>` +
			`<line x1="29" y1="20" x2="29" y2="40"/>` +
			`<line x1="38" y1="20" x2="38" y2="40"/>`
	case "event":
		// Event burst hub.
		return `<polygon points="30,12 46,30 30,48 14,30"/>` +
			`<circle cx="30" cy="30" r="5" fill="#ffffff" stroke="none"/>`
	case "logs":
		// Monitoring pulse + lines.
		return `<rect x="12" y="13" width="36" height="34" rx="3"/>` +
			`<polyline points="17,32 24,32 28,22 33,38 37,29 43,29"/>` +
			`<line x1="17" y1="41" x2="30" y2="41"/>`
	case "db":
		// Cylinder database.
		return `<ellipse cx="30" cy="18" rx="16" ry="6"/>` +
			`<path d="M14,18 L14,42 C14,45.5 21.2,48 30,48 C38.8,48 46,45.5 46,42 L46,18"/>` +
			`<path d="M14,30 C14,33.5 21.2,36 30,36 C38.8,36 46,33.5 46,30"/>`
	case "cache":
		// Lightning bolt inside chip.
		return `<rect x="14" y="14" width="32" height="32" rx="4"/>` +
			`<polygon points="33,18 22,32 30,32 27,42 38,28 30,28" fill="#ffffff" stroke="none"/>`
	case "storage":
		// Object bucket.
		return `<ellipse cx="30" cy="18" rx="15" ry="5"/>` +
			`<path d="M15,18 L19,44 C19.5,47 40.5,47 41,44 L45,18"/>` +
			`<path d="M22,29 Q30,35 38,29"/>`
	case "terraform":
		// Classic Terraform isometric blocks.
		return `<polygon points="13,12 25,19 25,33 13,26" fill="#ffffff" stroke="none"/>` +
			`<polygon points="27,20 39,27 39,41 27,34" fill="#ffffff" stroke="none"/>` +
			`<polygon points="27,36 39,43 39,51 27,44" fill="#ffffff" stroke="none" opacity="0.85"/>` +
			`<polygon points="41,20 51,14 51,28 41,34" fill="#ffffff" stroke="none" opacity="0.85"/>`
	case "client":
		// User silhouette.
		return `<circle cx="30" cy="22" r="8"/>` +
			`<path d="M15,47 C16,35 44,35 45,47"/>`
	default:
		// Clean cloud outline.
		return `<path d="M17,41 L43,41 C49,41 51,33 45,29 C45,20 36,16 30,21 C25,13 14,16 14,27 C9,29 10,41 17,41 Z"/>`
	}
}

func xmlEsc(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
