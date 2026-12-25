package canvas

import (
	"encoding/json"
	"encoding/xml"
	"strings"
	"testing"
)

func TestSketchSVG(t *testing.T) {
	shapes := []json.RawMessage{json.RawMessage(`{"kind":"pen","color":"#ffffff","width":4,"points":[{"x":10,"y":20},{"x":30,"y":40}],"pressures":[0.2,0.8]}`), json.RawMessage(`{"kind":"text","color":"#000000","size":16,"at":{"x":15,"y":25},"text":"<&\"</text><script>"}`)}
	svg, _, err := sketchSVG(shapes, []string{"node"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(svg), `data-coddy-shapes=`) || !strings.Contains(string(svg), `data-coddy-outline`) {
		t.Fatalf("missing sketch metadata or outline: %s", svg)
	}
	dec := xml.NewDecoder(strings.NewReader(string(svg)))
	for {
		_, err := dec.Token()
		if err != nil {
			if err.Error() != "EOF" {
				t.Fatal(err)
			}
			break
		}
	}
}
