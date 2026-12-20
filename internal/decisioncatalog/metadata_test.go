package decisioncatalog

import (
	"encoding/json"
	"testing"
)

func TestModalitiesInfo(t *testing.T) {
	tests := []struct {
		raw             string
		in, image, text *bool
	}{
		{`{"modalities":{"input":["text"," image/JPEG "],"output":["text","image/png"]}}`, boolValue(true), boolValue(true), boolValue(true)},
		{`{"modalities":{"input":["image/","notimage/png","imagexyz"],"output":["text"]}}`, boolValue(false), boolValue(false), boolValue(true)},
		{`{"modalities":{"input":["text","image"],"output":["text","image","decisions"]}}`, boolValue(true), boolValue(true), boolValue(true)},
		{`{"architecture":{"input_modalities":["text"],"output_modalities":["decisions"]}}`, boolValue(false), boolValue(false), boolValue(false)},
		{`{"modalities":{"input":["text"]}}`, boolValue(false), nil, nil},
		{`{"modalities":{"input":"bad","output":null},"type":"chat"}`, nil, nil, boolValue(true)},
		{`{"api":{"responses":{}}}`, nil, nil, boolValue(true)},
		{`{}`, nil, nil, nil},
	}
	for _, tc := range tests {
		var m Metadata
		if err := json.Unmarshal([]byte(tc.raw), &m); err != nil {
			t.Fatal(err)
		}
		in, image, text := m.ModalitiesInfo()
		for i, pair := range [][2]*bool{{in, tc.in}, {image, tc.image}, {text, tc.text}} {
			if (pair[0] == nil) != (pair[1] == nil) || pair[0] != nil && *pair[0] != *pair[1] {
				t.Errorf("%s field %d = %v want %v", tc.raw, i, pair[0], pair[1])
			}
		}
	}
}
func boolValue(v bool) *bool { return &v }
