package textenc

import (
	"bytes"
	"errors"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/ianaindex"
	xunicode "golang.org/x/text/encoding/unicode"
	"golang.org/x/text/encoding/unicode/utf32"
)

// ErrUnrepresentable means that text cannot be encoded in the target charset.
var ErrUnrepresentable = errors.New("text contains characters not representable in the target charset")

// EncodeUTF8 encodes valid UTF-8 in the given charset, preserving its BOM policy.
func EncodeUTF8(text, charset string, bom bool) ([]byte, error) {
	if !utf8.ValidString(text) {
		return nil, ErrUnrepresentable
	}
	var enc encoding.Encoding
	var prefix []byte
	switch strings.ToUpper(charset) {
	case "UTF-8":
		if bom {
			prefix = bomUTF8
		}
		return append(append([]byte{}, prefix...), []byte(text)...), nil
	case "UTF-16LE":
		enc = xunicode.UTF16(xunicode.LittleEndian, xunicode.IgnoreBOM)
		if bom {
			prefix = bomUTF16LE
		}
	case "UTF-16BE":
		enc = xunicode.UTF16(xunicode.BigEndian, xunicode.IgnoreBOM)
		if bom {
			prefix = bomUTF16BE
		}
	case "UTF-32LE":
		enc = utf32.UTF32(utf32.LittleEndian, utf32.IgnoreBOM)
		if bom {
			prefix = bomUTF32LE
		}
	case "UTF-32BE":
		enc = utf32.UTF32(utf32.BigEndian, utf32.IgnoreBOM)
		if bom {
			prefix = bomUTF32BE
		}
	default:
		var err error
		enc, err = ianaindex.IANA.Encoding(charset)
		if err != nil || enc == nil || bom {
			return nil, ErrUnrepresentable
		}
	}
	data, err := enc.NewEncoder().Bytes([]byte(text))
	if err != nil {
		return nil, ErrUnrepresentable
	}
	decoded, err := enc.NewDecoder().Bytes(data)
	if err != nil || !bytes.Equal(decoded, []byte(text)) {
		return nil, ErrUnrepresentable
	}
	return append(append([]byte{}, prefix...), data...), nil
}

// HasBOM reports whether a recognized Unicode byte order mark is present.
func HasBOM(data []byte) bool {
	return bytes.HasPrefix(data, bomUTF8) || bytes.HasPrefix(data, bomUTF32LE) || bytes.HasPrefix(data, bomUTF32BE) || bytes.HasPrefix(data, bomUTF16LE) || bytes.HasPrefix(data, bomUTF16BE)
}
