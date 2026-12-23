package acquisition

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jeansy91/fjolka/internal/scanner"
)

func TestIsScanBusy(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"no error", nil, false},
		{"running scan", scanner.ErrRunning, true},
		{"wrapped running scan", fmt.Errorf("scan album: %w", scanner.ErrRunning), true},
		{"other error", errors.New("disk full"), false},
	} {
		if got := isScanBusy(tc.err); got != tc.want {
			t.Errorf("%s: isScanBusy = %v, want %v", tc.name, got, tc.want)
		}
	}
}
