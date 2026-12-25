package canvas

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"strconv"
	"unicode/utf8"
)

type sketchBounds struct{ x, y, width, height int }
type sketchPoint struct {
	X *float64 `json:"x"`
	Y *float64 `json:"y"`
}
type sketchShape struct {
	Kind      string        `json:"kind"`
	Color     string        `json:"color"`
	Width     *float64      `json:"width,omitempty"`
	Size      *float64      `json:"size,omitempty"`
	Points    []sketchPoint `json:"points,omitempty"`
	Pressures []float64     `json:"pressures,omitempty"`
	A         *sketchPoint  `json:"a,omitempty"`
	B         *sketchPoint  `json:"b,omitempty"`
	At        *sketchPoint  `json:"at,omitempty"`
	Text      string        `json:"text,omitempty"`
}

func (s sketchShape) MarshalJSON() ([]byte, error) {
	fields := map[string]any{"kind": s.Kind, "color": s.Color}
	switch s.Kind {
	case "text":
		fields["size"], fields["at"], fields["text"] = s.Size, s.At, s.Text
	case "pen":
		fields["width"], fields["points"] = s.Width, s.Points
		if s.Pressures != nil {
			fields["pressures"] = s.Pressures
		}
	default:
		fields["width"], fields["a"], fields["b"] = s.Width, s.A, s.B
	}
	return json.Marshal(fields)
}

// Keep generated sketches readable through Files and the browser sketch parser.
const maxSketchSVG = 4_000_000

var errSketchSVGSize = errors.New("sketch SVG exceeds 4 MB; split the drawing into smaller sketches")

// Write records overflow in full so renderSketch checks all writes once,
// including those made by fmt and xml.
type sketchSVGBuffer struct {
	data bytes.Buffer
	full bool
}

func (b *sketchSVGBuffer) Write(p []byte) (int, error) {
	if b.full || len(p) > maxSketchSVG-b.data.Len() {
		b.full = true
		return 0, errSketchSVGSize
	}
	return b.data.Write(p)
}

func (b *sketchSVGBuffer) write(s string) {
	if b.full || len(s) > maxSketchSVG-b.data.Len() {
		b.full = true
		return
	}
	b.data.WriteString(s)
}

func (b *sketchSVGBuffer) attr(name string, value []byte) {
	b.write(" " + name + `="`)
	_ = xml.EscapeText(b, value)
	b.write(`"`)
}

type sketchGeometry struct {
	shapes                 []sketchShape
	box                    sketchBounds
	minX, minY, maxX, maxY float64
}

func (g sketchGeometry) fits(box sketchBounds) bool {
	return box.width >= 60 && box.height >= 40 && box.width <= 20000 && box.height <= 20000 &&
		g.minX >= float64(box.x) && g.minY >= float64(box.y) &&
		g.maxX <= float64(box.x)+float64(box.width) && g.maxY <= float64(box.y)+float64(box.height)
}

func sketchSVG(raw []json.RawMessage, over []string) ([]byte, sketchBounds, error) {
	g, err := prepareSketch(raw)
	if err != nil {
		return nil, sketchBounds{}, err
	}
	svg, err := renderSketch(g.shapes, g.box, over, "", "")
	return svg, g.box, err
}

func prepareSketch(raw []json.RawMessage) (sketchGeometry, error) {
	if len(raw) == 0 || len(raw) > 5000 {
		return sketchGeometry{}, errors.New("invalid sketch size")
	}

	shapes := make([]sketchShape, 0, len(raw))
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	point := func(p *sketchPoint, pad float64) error {
		if p == nil || p.X == nil || p.Y == nil || math.IsNaN(*p.X) || math.IsNaN(*p.Y) || math.Abs(*p.X) > 1e7 || math.Abs(*p.Y) > 1e7 {
			return errors.New("invalid sketch coordinate")
		}
		minX = math.Min(minX, *p.X-pad)
		minY = math.Min(minY, *p.Y-pad)
		maxX = math.Max(maxX, *p.X+pad)
		maxY = math.Max(maxY, *p.Y+pad)
		return nil
	}
	for _, r := range raw {
		var s sketchShape
		var fields map[string]json.RawMessage
		if json.Unmarshal(r, &fields) != nil || fields == nil {
			return sketchGeometry{}, errors.New("invalid sketch shape")
		}
		dec := json.NewDecoder(bytes.NewReader(r))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&s); err != nil {
			return sketchGeometry{}, err
		}
		if !editHexColor.MatchString(s.Color) {
			return sketchGeometry{}, errors.New("invalid sketch color")
		}
		if s.Kind == "text" {
			if v, ok := fields["text"]; !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
				return sketchGeometry{}, errors.New("text is required")
			}
			if s.Size == nil || *s.Size < 1 || *s.Size > 256 || len(s.Text) > 20000 {
				return sketchGeometry{}, errors.New("invalid text shape")
			}
			if err := point(s.At, 0); err != nil {
				return sketchGeometry{}, err
			}
			maxX = math.Max(maxX, *s.At.X+sketchTextWidth(s))
			maxY = math.Max(maxY, *s.At.Y+*s.Size)
		} else {
			if s.Width == nil || *s.Width < 0.1 || *s.Width > 256 {
				return sketchGeometry{}, errors.New("invalid sketch width")
			}
			pad := *s.Width * 0.825
			switch s.Kind {
			case "pen":
				if len(s.Points) < 1 || len(s.Points) > 100000 || (s.Pressures != nil && len(s.Pressures) != len(s.Points)) || bytes.Equal(bytes.TrimSpace(fields["pressures"]), []byte("null")) {
					return sketchGeometry{}, errors.New("invalid pen points")
				}
				if rawPressures, ok := fields["pressures"]; ok {
					var entries []json.RawMessage
					if err := json.Unmarshal(rawPressures, &entries); err != nil {
						return sketchGeometry{}, errors.New("invalid pen pressure")
					}
					for _, entry := range entries {
						if bytes.Equal(bytes.TrimSpace(entry), []byte("null")) {
							return sketchGeometry{}, errors.New("invalid pen pressure")
						}
					}
				}
				for i := range s.Points {
					if err := point(&s.Points[i], pad); err != nil {
						return sketchGeometry{}, err
					}
				}
				for _, p := range s.Pressures {
					if p < 0 || p > 1 {
						return sketchGeometry{}, errors.New("invalid pen pressure")
					}
				}
			case "rect", "ellipse", "arrow":
				if err := point(s.A, pad); err != nil {
					return sketchGeometry{}, err
				}
				if err := point(s.B, pad); err != nil {
					return sketchGeometry{}, err
				}
				if s.Kind == "arrow" {
					for _, p := range sketchArrow(s.A, s.B, *s.Width) {
						if err := point(&p, pad); err != nil {
							return sketchGeometry{}, err
						}
					}
				}
			default:
				return sketchGeometry{}, errors.New("invalid sketch kind")
			}
		}
		allowed := map[string]bool{"kind": true, "color": true}
		switch s.Kind {
		case "text":
			allowed["size"] = true
			allowed["at"] = true
			allowed["text"] = true
		case "pen":
			allowed["width"] = true
			allowed["points"] = true
			allowed["pressures"] = true
		default:
			allowed["width"] = true
			allowed["a"] = true
			allowed["b"] = true
		}
		for key := range fields {
			if !allowed[key] {
				return sketchGeometry{}, errors.New("invalid field for sketch shape")
			}
		}
		shapes = append(shapes, s)
	}
	x, y := math.Floor(minX), math.Floor(minY)
	w, h := math.Max(60, math.Ceil(maxX)-x), math.Max(40, math.Ceil(maxY)-y)
	if w > 20000 || h > 20000 {
		return sketchGeometry{}, errors.New("sketch exceeds side limit")
	}
	return sketchGeometry{shapes: shapes, box: sketchBounds{int(x), int(y), int(w), int(h)}, minX: minX, minY: minY, maxX: maxX, maxY: maxY}, nil
}

func sketchTextWidth(s sketchShape) float64 {
	return *s.Size * float64(utf8.RuneCountInString(s.Text)) * .7
}

// renderSketch translates the prepared shapes in place and renders them once.
func renderSketch(shapes []sketchShape, bounds sketchBounds, over []string, pictureID, pictureFile string) ([]byte, error) {
	if len(over) > 50 {
		return nil, errors.New("invalid sketch size")
	}
	x, y := float64(bounds.x), float64(bounds.y)

	for i := range shapes {
		s := &shapes[i]
		shift := func(p *sketchPoint) {
			if p != nil {
				a, b := *p.X-x, *p.Y-y
				p.X = &a
				p.Y = &b
			}
		}
		shift(s.A)
		shift(s.B)
		shift(s.At)
		for j := range s.Points {
			shift(&s.Points[j])
		}
	}
	metadata, err := json.Marshal(shapes)
	if err != nil {
		return nil, err
	}
	if over == nil {
		over = []string{}
	}
	ids, err := json.Marshal(over)
	if err != nil {
		return nil, err
	}
	if len(metadata) > 1<<20 {
		return nil, errors.New("sketch is too large")
	}
	var out sketchSVGBuffer
	num := func(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }
	_, _ = fmt.Fprintf(&out, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" data-coddy-sketch="1"`, bounds.width, bounds.height, bounds.width, bounds.height)
	out.attr("data-coddy-over", ids)
	out.attr("data-coddy-shapes", metadata)
	if pictureID != "" {
		out.attr("data-coddy-picture", []byte(pictureID))
		out.attr("data-coddy-picture-file", []byte(pictureFile))
	}
	out.write(">")
	for _, s := range shapes {
		if out.full {
			break
		}
		var elem string
		width := 1.0
		if s.Width != nil {
			width = *s.Width
		}
		coord := func(p *sketchPoint) string { return num(*p.X) + " " + num(*p.Y) }
		lum := sketchLuminance(s.Color)
		draw := func(element string, width float64, filled bool, text string) {
			if out.full {
				return
			}
			end := func() {
				if s.Kind == "text" {
					out.write(">")
					_ = xml.EscapeText(&out, []byte(text))
					out.write("</text>")
				} else {
					out.write("/>")
				}
			}
			if lum < .1 || lum > .9 {
				opposite := "#ffffff"
				if lum > .9 {
					opposite = "#000000"
				}
				fill := "none"
				if filled {
					fill = opposite
				}
				_, _ = fmt.Fprintf(&out, `%s data-coddy-outline="1" stroke="%s" stroke-width="%s" stroke-linecap="round" stroke-linejoin="round" opacity="0.3" fill="%s"`, element, opposite, num(width*1.5), fill)
				end()
			}
			fill := "none"
			if filled {
				fill = s.Color
			}
			_, _ = fmt.Fprintf(&out, `%s stroke="%s" stroke-width="%s" stroke-linecap="round" stroke-linejoin="round" fill="%s"`, element, s.Color, num(width), fill)
			end()
		}
		if s.Kind == "pen" {
			widthAt := func(i int) float64 {
				if len(s.Pressures) == 0 {
					return width
				}
				return width * math.Max(.35, math.Min(1.65, .35+1.3*s.Pressures[i]))
			}
			mid := func(a, b sketchPoint) sketchPoint {
				x, y := (*a.X+*b.X)/2, (*a.Y+*b.Y)/2
				return sketchPoint{X: &x, Y: &y}
			}
			if len(s.Points) == 1 {
				draw(`<path d="M `+coord(&s.Points[0])+` L `+coord(&s.Points[0])+`"`, widthAt(0), false, "")
			}
			for i := 0; !out.full && i+1 < len(s.Points); i++ {
				a, b := s.Points[i], s.Points[i+1]
				if len(s.Points) == 2 {
					draw(`<path d="M `+coord(&a)+` L `+coord(&b)+`"`, widthAt(1), false, "")
					continue
				}
				m := mid(a, b)
				if i == 0 {
					draw(`<path d="M `+coord(&a)+` L `+coord(&m)+`"`, widthAt(0), false, "")
				}
				if i+2 < len(s.Points) {
					next := mid(b, s.Points[i+2])
					draw(`<path d="M `+coord(&m)+` Q `+coord(&b)+` `+coord(&next)+`"`, widthAt(i+1), false, "")
				} else {
					draw(`<path d="M `+coord(&m)+` L `+coord(&b)+`"`, widthAt(i+1), false, "")
				}
			}
			continue
		}
		switch s.Kind {
		case "arrow":
			dx, dy := *s.B.X-*s.A.X, *s.B.Y-*s.A.Y
			length := math.Hypot(dx, dy)
			if length == 0 {
				length = 1
			}
			head := math.Min(width*4+6, length*.6)
			x, y := *s.B.X-dx/length*head*.5, *s.B.Y-dy/length*head*.5
			end := sketchPoint{X: &x, Y: &y}
			elem = `<path d="M ` + coord(s.A) + ` L ` + coord(&end) + `"`
		case "rect":
			elem = fmt.Sprintf(`<rect x="%s" y="%s" width="%s" height="%s"`, num(math.Min(*s.A.X, *s.B.X)), num(math.Min(*s.A.Y, *s.B.Y)), num(math.Abs(*s.A.X-*s.B.X)), num(math.Abs(*s.A.Y-*s.B.Y)))
		case "ellipse":
			elem = fmt.Sprintf(`<ellipse cx="%s" cy="%s" rx="%s" ry="%s"`, num((*s.A.X+*s.B.X)/2), num((*s.A.Y+*s.B.Y)/2), num(math.Abs(*s.A.X-*s.B.X)/2), num(math.Abs(*s.A.Y-*s.B.Y)/2))
		case "text":
			elem = fmt.Sprintf(`<text x="%s" y="%s" font-size="%s" dominant-baseline="text-before-edge"`, num(*s.At.X), num(*s.At.Y), num(*s.Size))
			if length := sketchTextWidth(s); length > 0 {
				elem += ` textLength="` + num(length) + `" lengthAdjust="spacingAndGlyphs"`
			}
		}
		draw(elem, width, s.Kind == "text", s.Text)
		if s.Kind == "arrow" {
			head := sketchArrow(s.A, s.B, width)
			draw(`<path d="M `+coord(&head[0])+` L `+coord(&head[1])+` L `+coord(&head[2])+` Z"`, width, true, "")
		}
	}
	out.write("</svg>")
	if out.full {
		return nil, errSketchSVGSize
	}
	return out.data.Bytes(), nil
}

func sketchArrow(a, b *sketchPoint, width float64) [3]sketchPoint {
	dx, dy := *b.X-*a.X, *b.Y-*a.Y
	length := math.Hypot(dx, dy)
	if length == 0 {
		length = 1
	}
	ux, uy := dx/length, dy/length
	head := math.Min(width*4+6, length*.6)
	half := head * .55
	bx, by := *b.X-ux*head, *b.Y-uy*head
	point := func(x, y float64) sketchPoint { return sketchPoint{X: &x, Y: &y} }
	return [3]sketchPoint{point(*b.X, *b.Y), point(bx-uy*half, by+ux*half), point(bx+uy*half, by-ux*half)}
}

func sketchLuminance(color string) float64 {
	var r, g, b uint8
	_, _ = fmt.Sscanf(color, "#%02x%02x%02x", &r, &g, &b)
	linear := func(c uint8) float64 {
		v := float64(c) / 255
		if v <= .04045 {
			return v / 12.92
		}
		return math.Pow((v+.055)/1.055, 2.4)
	}
	return .2126*linear(r) + .7152*linear(g) + .0722*linear(b)
}
