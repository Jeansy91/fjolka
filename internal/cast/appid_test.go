package cast

import (
	"regexp"
	"testing"
)

func TestFjolkaAppID(t *testing.T) {
	if !regexp.MustCompile(`^([0-9A-F]{8})?$`).MatchString(FjolkaAppID) {
		t.Errorf("FjolkaAppID = %q, want empty or 8 uppercase hex characters", FjolkaAppID)
	}
}
