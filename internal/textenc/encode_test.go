package textenc

import (
	"bytes"
	"errors"
	"testing"
)

func TestEncodeUTF8RoundTrip(t *testing.T) {
	for _, tc := range []struct {
		charset string
		bom     bool
		text    string
	}{
		{"UTF-8", false, "hello Ω\n"}, {"UTF-8", true, "hello Ω\n"},
		{"UTF-16LE", true, "hello Ω\n"}, {"UTF-16BE", true, "hello Ω\n"},
		{"UTF-32LE", true, "hello Ω\n"}, {"UTF-32BE", true, "hello Ω\n"},
		{"windows-1251", false, "Привет мир\n"},
	} {
		t.Run(tc.charset, func(t *testing.T) {
			encoded, err := EncodeUTF8(tc.text, tc.charset, tc.bom)
			if err != nil {
				t.Fatal(err)
			}
			if HasBOM(encoded) != tc.bom {
				t.Fatalf("BOM: %x", encoded)
			}
			// Decode the Unicode variants using the public detector. Legacy detection is
			// heuristic, so verify its bytes through the known charset encoder instead.
			if tc.charset == "windows-1251" {
				if !bytes.Contains(encoded, []byte{0xcf, 0xf0, 0xe8}) {
					t.Fatalf("legacy bytes: %x", encoded)
				}
				return
			}
			decoded, _, err := DecodeToUTF8(encoded)
			if err != nil || decoded != tc.text {
				t.Fatalf("decode %q: %v", decoded, err)
			}
		})
	}
	if _, err := EncodeUTF8("😀", "windows-1251", false); !errors.Is(err, ErrUnrepresentable) {
		t.Fatalf("unrepresentable: %v", err)
	}
}

func TestEncodeUTF8RejectsInvalidAndUnrepresentable(t *testing.T) {
	for _, tc := range []struct {
		text, charset string
		bom           bool
	}{
		{string([]byte{0xff}), "UTF-8", false},
		{"😀", "ISO-8859-1", false},
		{"x", "windows-1251", true},
		{"x", "not-a-charset", false},
	} {
		if _, err := EncodeUTF8(tc.text, tc.charset, tc.bom); !errors.Is(err, ErrUnrepresentable) {
			t.Errorf("%q %s: %v", tc.text, tc.charset, err)
		}
	}
	for _, data := range [][]byte{bomUTF8, bomUTF16LE, bomUTF16BE, bomUTF32LE, bomUTF32BE} {
		if !HasBOM(data) {
			t.Errorf("missing BOM %x", data)
		}
	}
	if HasBOM([]byte{0xef, 0xbb}) || HasBOM([]byte("ordinary")) {
		t.Fatal("false BOM")
	}
}
