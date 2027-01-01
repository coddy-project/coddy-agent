//go:build scheduler

// Package chatjson decodes the flat, security-sensitive objects used by
// scheduler chat permissions. Standard struct decoding folds case and accepts
// duplicate keys, including contradictory restrictions.
package chatjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// Decode consumes fields as they appear. Only omitted keys remain on success.
func Decode(raw []byte, fields map[string]any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if start, err := dec.Token(); err != nil || start != json.Delim('{') || !json.Valid(raw) {
		return errors.New("expected a single JSON object")
	}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return err
		}
		key, _ := token.(string)
		dst, ok := fields[key]
		if !ok {
			return fmt.Errorf("unknown or duplicate field %q", key)
		}
		delete(fields, key)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return err
		}
		if bytes.Equal(value, []byte("null")) {
			return fmt.Errorf("null field %q", key)
		}
		if err := json.Unmarshal(value, dst); err != nil {
			return err
		}
	}
	return nil
}
