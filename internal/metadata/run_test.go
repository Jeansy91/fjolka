package metadata

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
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
	m := New(noDatabase(t), musicbrainz.New(musicbrainz.Options{BaseURL: "http://127.0.0.1:1"}), true, slog.New(slog.NewTextHandler(lines, nil)))
	m.OnFinish(func(context.Context) { t.Error("follow-up after a failed or cancelled run") })

	if err := m.Run(context.Background(), Options{}); err == nil {
		t.Fatal("run without a database")
	}
	wantQuiet(t, lines)

	if err := m.Start(context.Background(), Options{}); err != nil {
		t.Fatal(err)
	}
	wantLog(t, lines, "metadata matching failed")

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := m.Start(cancelled, Options{}); err != nil {
		t.Fatal(err)
	}
	wantQuiet(t, lines)
}
