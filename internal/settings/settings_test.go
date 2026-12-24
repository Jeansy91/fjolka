package settings_test

import (
	"strconv"
	"sync"
	"testing"

	"github.com/jeansy91/fjolka/internal/settings"
	"github.com/jeansy91/fjolka/internal/testdb"
)

func TestGetOrSet(t *testing.T) {
	s := settings.New(testdb.New(t))
	got := make([]string, 8)
	var wg sync.WaitGroup
	for i := range got {
		wg.Go(func() {
			v, err := s.GetOrSet(t.Context(), "key", strconv.Itoa(i))
			if err != nil {
				t.Error(err)
			}
			got[i] = v
		})
	}
	wg.Wait()
	stored, err := s.Get(t.Context(), "key", "")
	if err != nil || stored == "" {
		t.Fatalf("Get = %q, %v", stored, err)
	}
	for _, v := range got {
		if v != stored {
			t.Errorf("GetOrSet = %q, stored %q", v, stored)
		}
	}
}
