package llm

import (
	"fmt"
	"io"
	"testing"
)

func TestPromptCacheAuxiliaryPreflight(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{fmt.Errorf("adapter: %w", ErrResponsesAuxiliaryIncompatible), true},
		{fmt.Errorf("adapter: %w", errResponsesAuxiliaryTransformed), false},
		{io.ErrUnexpectedEOF, false},
		{nil, false},
	} {
		if IsResponsesAuxiliaryPreflightError(tc.err) != tc.want {
			t.Errorf("preflight(%v) want %v", tc.err, tc.want)
		}
	}
}
