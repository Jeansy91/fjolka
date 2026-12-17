package artistinfo

import (
	"os"
	"testing"

	"github.com/jeansy91/fjolka/internal/safehttp"
)

func TestMain(m *testing.M) {
	// Tests serve fixtures from httptest servers on loopback.
	safehttp.AllowLoopback = true
	os.Exit(m.Run())
}
