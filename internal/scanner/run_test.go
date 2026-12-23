package scanner

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/testdb"
)

type logLines chan string

func (l logLines) Write(p []byte) (int, error) { l <- string(p); return len(p), nil }

// Unlike the other jobs, a scan logs its failure also when it was cancelled.
func TestFailedStartIsLoggedAndSkipsFollowUp(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, ctx := range map[string]context.Context{"failed": context.Background(), "cancelled": cancelled} {
		lines := make(logLines, 10)
		s := New(nil, filepath.Join(t.TempDir(), "gone"), 1, slog.New(slog.NewTextHandler(lines, nil)))
		s.OnFinish(func(context.Context) { t.Errorf("%s: follow-up after a failed scan", name) })
		if err := s.Start(ctx, false); err != nil {
			t.Fatal(err)
		}
		select {
		case line := <-lines:
			if !strings.Contains(line, "library scan failed") {
				t.Errorf("%s: log %q", name, line)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: nothing logged", name)
		}
		if s.Busy() {
			t.Errorf("%s: still busy", name)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestFollowUpAfterStartOnly(t *testing.T) {
	s := New(testdb.New(t), t.TempDir(), 1, slog.New(slog.NewTextHandler(io.Discard, nil)))
	done := make(chan bool, 2)
	s.OnFinish(func(context.Context) { done <- s.Busy() })
	if err := s.Run(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if len(done) != 0 {
		t.Fatal("follow-up after Run")
	}
	if err := s.Start(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	select {
	case busy := <-done:
		if busy {
			t.Error("follow-up started while the scan still counts as running")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("follow-up not started")
	}
}

func TestNoScanWhileHeld(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	s := New(nil, root, 1, nil)
	release, err := s.Hold()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	_, held := s.Hold()
	for name, err := range map[string]error{
		"hold": held, "start": s.Start(ctx, false), "run": s.Run(ctx, false), "path": s.RunPath(ctx, root),
	} {
		if !errors.Is(err, ErrRunning) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestRunReleasesAfterPanic(t *testing.T) {
	// Without a pool the scan panics when it loads the known files.
	s := New(nil, t.TempDir(), 1, slog.New(slog.NewTextHandler(io.Discard, nil)))
	func() {
		defer func() {
			if recover() == nil {
				t.Error("no panic")
			}
		}()
		_ = s.Run(context.Background(), false)
	}()
	if s.Busy() {
		t.Error("still busy after a panic")
	}
}
