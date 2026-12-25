package canvas

import (
	"encoding/json"
	"testing"
)

func TestSketchRejectsInvalidShapes(t *testing.T) {
	for _, raw := range []string{
		`{"kind":"rect","color":"red\" onload=\"x","width":3,"a":{"x":0,"y":0},"b":{"x":1,"y":1}}`,
		`{"kind":"rect","color":"#123456","width":3,"a":{"x":null,"y":0},"b":{"x":1,"y":1}}`,
		`{"kind":"rect","color":"#123456","width":3,"a":{"x":0,"y":0},"b":{"x":30000,"y":1}}`,
		`{"kind":"pen","color":"#123456","width":3,"points":[{"x":0,"y":0},{"x":1,"y":1}],"pressures":[0.5]}`,
		`{"kind":"pen","color":"#123456","width":3,"points":[{"x":0,"y":0},{"x":1,"y":1}],"pressures":[0.5,null]}`,
	} {
		t.Run(raw, func(t *testing.T) {
			if _, _, err := sketchSVG([]json.RawMessage{json.RawMessage(raw)}, nil); err == nil {
				t.Fatal("accepted invalid shape")
			}
		})
	}
}
