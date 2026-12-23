package artwork

import "testing"

func TestUserAgent(t *testing.T) {
	for version, want := range map[string]string{
		"1.2": "Fjolka/1.2 ( https://github.com/Jeansy91/fjolka )",
		"":    "Fjolka/dev ( https://github.com/Jeansy91/fjolka )",
	} {
		if got := userAgent(version); got != want {
			t.Errorf("userAgent(%q) = %q, want %q", version, got, want)
		}
	}
}
