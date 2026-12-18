package api

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"testing"

	"github.com/jeansy91/fjolka/internal/artwork"
)

func TestLookupDetail(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{&artwork.StatusError{Code: 502, Status: "502 Bad Gateway"}, "HTTP 502"},
		{fmt.Errorf("artwork: %w", context.DeadlineExceeded), "timeout"},
		{fmt.Errorf("artwork: %w", syscall.ECONNREFUSED), "connection refused"},
		{errors.New("musicbrainz: 500 Internal Server Error"), "HTTP 500"},
		{errors.New("something with http://secret/url?key=1"), ""},
		{nil, ""},
	} {
		if got := lookupDetail(c.err); got != c.want {
			t.Errorf("lookupDetail(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}
