package similarity

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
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

func TestFailedStartLogsUnlessCancelled(t *testing.T) {
	lines := make(logLines, 10)
	s := New(Options{Pool: noDatabase(t), Log: slog.New(slog.NewTextHandler(lines, nil))})
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantLog(t, lines, "similarity job failed")

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	// The first run has logged, but may not have released the job yet.
	for err := s.Start(cancelled); err != nil; err = s.Start(cancelled) {
		time.Sleep(time.Millisecond)
	}
	wantQuiet(t, lines)
}
