package artwork

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/settings"
)

type logLines chan string

func (l logLines) Write(p []byte) (int, error) { l <- string(p); return len(p), nil }

// noDatabase returns a pool whose queries all fail.
func noDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), "postgres://nobody@127.0.0.1:1/nothing?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// wantLog waits for a log line containing msg.
func wantLog(t *testing.T, lines logLines, msg string) {
	t.Helper()
	select {
	case line := <-lines:
		if !strings.Contains(line, msg) {
			t.Errorf("log %q, want %q", line, msg)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("%q not logged", msg)
	}
}

// wantQuiet checks that the finished run logs nothing.
func wantQuiet(t *testing.T, lines logLines) {
	t.Helper()
	select {
	case line := <-lines:
		t.Errorf("logged %q", line)
	case <-time.After(100 * time.Millisecond):
	}
}

// The artwork follow-up also runs after a failed job, but not after a
// cancelled one and not after Run.
func TestFollowUpAfterFailedStart(t *testing.T) {
	lines := make(logLines, 10)
	pool := noDatabase(t)
	s := New(Options{Pool: pool, Settings: settings.New(pool), Online: true, Log: slog.New(slog.NewTextHandler(lines, nil))})
	done := make(chan bool, 10)
	s.OnFinish(func(context.Context) { done <- s.runner.Running() })

	if err := s.Run(context.Background()); err == nil || errors.Is(err, ErrRunning) {
		t.Fatalf("run without a database: %v", err)
	}
	wantQuiet(t, lines)
	if len(done) != 0 {
		t.Fatal("follow-up after Run")
	}

	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantLog(t, lines, "artwork job failed")
	select {
	case running := <-done:
		if running {
			t.Error("follow-up started while the job still counts as running")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no follow-up after a failed run")
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Start(cancelled); err != nil {
		t.Fatal(err)
	}
	wantQuiet(t, lines)
	if len(done) != 0 {
		t.Error("follow-up after a cancelled run")
	}
}
