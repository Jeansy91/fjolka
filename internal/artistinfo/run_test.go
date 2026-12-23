package artistinfo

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

// The artist info follow-up is part of the run: it also comes after Run and
// after failures, while the job still counts as running, but not after a
// cancelled run.
func TestFollowUpIsPartOfTheRun(t *testing.T) {
	lines := make(logLines, 10)
	s := New(Options{Pool: noDatabase(t), Online: true, Log: slog.New(slog.NewTextHandler(lines, nil))})
	done := make(chan bool, 10)
	s.OnFinish(func(context.Context) { done <- s.runner.Running() })

	if err := s.Run(context.Background()); err == nil {
		t.Fatal("run without a database")
	}
	wantQuiet(t, lines)
	if len(done) != 1 || !<-done {
		t.Fatal("want the follow-up during a failed Run")
	}

	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantLog(t, lines, "artist info job failed")
	if len(done) != 1 || !<-done {
		t.Fatal("want the follow-up during a failed Start, before the error is logged")
	}

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	// The failed run has logged, but may not have released the job yet.
	for err := s.Start(cancelled); err != nil; err = s.Start(cancelled) {
		time.Sleep(time.Millisecond)
	}
	wantQuiet(t, lines)
	if len(done) != 0 {
		t.Error("follow-up after a cancelled run")
	}
}
