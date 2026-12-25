package canvas

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"io"
	"os"
	"strings"
	"testing"
)

func TestSketchRoundTripAndSVGSubset(t *testing.T) {
	shapes := []json.RawMessage{json.RawMessage(`{"kind":"pen","color":"#2dd4bf","width":3,"points":[{"x":100,"y":200},{"x":110,"y":220}],"pressures":[0.2,0.8]}`), json.RawMessage(`{"kind":"text","color":"#000000","size":12,"at":{"x":100,"y":210},"text":"<&\"</text><script>"}`)}
	svg, box, err := sketchSVG(shapes, []string{"covered"})
	if err != nil {
		t.Fatal(err)
	}
	dec := xml.NewDecoder(strings.NewReader(string(svg)))
	var metadata string
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if el, ok := tok.(xml.StartElement); ok {
			switch el.Name.Local {
			case "svg", "path", "rect", "ellipse", "text":
			default:
				t.Fatalf("unexpected element %s", el.Name.Local)
			}
			for _, a := range el.Attr {
				if strings.HasPrefix(strings.ToLower(a.Name.Local), "on") || a.Name.Local == "href" || a.Name.Local == "style" || strings.Contains(strings.ToLower(a.Value), "url(") {
					t.Fatalf("unsafe attribute: %+v", a)
				}
				if a.Name.Local == "data-coddy-shapes" {
					metadata = a.Value
				}
			}
		}
	}
	var got []sketchShape
	if err := json.Unmarshal([]byte(metadata), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got[0].Pressures) != 2 || *got[0].Points[0].X+float64(box.x) != 100 || *got[0].Points[0].Y+float64(box.y) != 200 || got[1].Text != `<&"</text><script>` {
		t.Fatalf("roundtrip mismatch: %s", metadata)
	}
}

func TestSketchRoundTripEmptyText(t *testing.T) {
	svg, _, err := sketchSVG([]json.RawMessage{json.RawMessage(`{"kind":"text","color":"#123456","size":12,"at":{"x":1,"y":2},"text":""}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var root struct {
		Shapes string `xml:"data-coddy-shapes,attr"`
	}
	if err := xml.Unmarshal(svg, &root); err != nil {
		t.Fatal(err)
	}
	var shapes []map[string]any
	if err := json.Unmarshal([]byte(root.Shapes), &shapes); err != nil {
		t.Fatal(err)
	}
	if text, ok := shapes[0]["text"].(string); !ok || text != "" {
		t.Fatalf("missing empty text: %s", root.Shapes)
	}
}

func TestSketchRoundTripEveryVariant(t *testing.T) {
	raw := []json.RawMessage{
		json.RawMessage(`{"kind":"pen","color":"#ffffff","width":2,"points":[{"x":100,"y":200},{"x":110,"y":220}],"pressures":[0.2,0.8]}`),
		json.RawMessage(`{"kind":"ellipse","color":"#000000","width":2,"a":{"x":101,"y":202},"b":{"x":103,"y":204}}`),
		json.RawMessage(`{"kind":"rect","color":"#123456","width":2,"a":{"x":101,"y":202},"b":{"x":103,"y":204}}`),
		json.RawMessage(`{"kind":"arrow","color":"#123456","width":2,"a":{"x":101,"y":202},"b":{"x":103,"y":204}}`),
		json.RawMessage(`{"kind":"text","color":"#123456","size":12,"at":{"x":101,"y":202},"text":"<&\"</text><script>"}`),
	}
	svg, box, err := sketchSVG(raw, []string{"covered"})
	if err != nil {
		t.Fatal(err)
	}
	if box.x != 98 || box.y != 198 {
		t.Fatalf("unexpected origin: %+v", box)
	}
	golden, err := os.ReadFile("testdata/sketch-golden.svg")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(svg, golden) {
		t.Fatal("SVG differs from shared fixture")
	}
	var root struct {
		Shapes string `xml:"data-coddy-shapes,attr"`
		Over   string `xml:"data-coddy-over,attr"`
	}
	if err := xml.Unmarshal(svg, &root); err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	if err := json.Unmarshal([]byte(root.Shapes), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 || root.Over != `["covered"]` {
		t.Fatalf("metadata: %s %s", root.Shapes, root.Over)
	}
	for i, kind := range []string{"pen", "ellipse", "rect", "arrow", "text"} {
		if got[i]["kind"] != kind {
			t.Fatalf("wrong shape: %v", got[i])
		}
	}
}

func TestSketchWideTextConstrainedToBounds(t *testing.T) {
	raw := []json.RawMessage{json.RawMessage(`{"kind":"text","color":"#ffffff","size":32,"at":{"x":100,"y":200},"text":"ＷＷＷＷＷ"}`)}
	svg, box, err := sketchSVG(raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	dec := xml.NewDecoder(bytes.NewReader(svg))
	count := 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		el, ok := tok.(xml.StartElement)
		if !ok || el.Name.Local != "text" {
			continue
		}
		count++
		attrs := map[string]string{}
		for _, a := range el.Attr {
			attrs[a.Name.Local] = a.Value
		}
		if attrs["textLength"] != "112" || attrs["lengthAdjust"] != "spacingAndGlyphs" {
			t.Fatalf("text can exceed layout width %d: %v", box.width, attrs)
		}
	}
	if count != 2 {
		t.Fatalf("expected glyphs and outline, got %d", count)
	}
}
