package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/artistfiles"
	"github.com/jeansy91/fjolka/internal/artistinfo"
	"github.com/jeansy91/fjolka/internal/artwork"
	"github.com/jeansy91/fjolka/internal/config"
	"github.com/jeansy91/fjolka/internal/covercheck"
	"github.com/jeansy91/fjolka/internal/metadata"
	"github.com/jeansy91/fjolka/internal/scanner"
)

type ctxKey struct{}

// named returns a context that the recorded calls show by name.
func named(name string) context.Context {
	return context.WithValue(context.Background(), ctxKey{}, name)
}

func ctxName(ctx context.Context) string {
	name, _ := ctx.Value(ctxKey{}).(string)
	return name
}

// recorder collects the calls on all fake jobs in order.
type recorder struct{ calls []string }

func (r *recorder) add(ctx context.Context, call string) {
	r.calls = append(r.calls, call+" "+ctxName(ctx))
}

// take returns the calls since the last take.
func (r *recorder) take() []string {
	calls := r.calls
	r.calls = nil
	return calls
}

type fakeScanner struct {
	rec   *recorder
	err   error
	run   func() error // replaces err for Run if set
	after func(context.Context)
}

func (f *fakeScanner) Run(ctx context.Context, full bool) error {
	f.rec.add(ctx, fmt.Sprintf("scan full=%t", full))
	if f.run != nil {
		return f.run()
	}
	return f.err
}

func (f *fakeScanner) RunPath(ctx context.Context, dir string) error {
	f.rec.add(ctx, "scanPath "+dir)
	return f.err
}

func (f *fakeScanner) RescanPath(ctx context.Context, dir string) error {
	f.rec.add(ctx, "rescanPath "+dir)
	return f.err
}

func (f *fakeScanner) OnFinish(fn func(context.Context)) { f.after = fn }

type fakeMatcher struct {
	rec   *recorder
	err   error
	after func(context.Context)
}

func (f *fakeMatcher) Start(ctx context.Context, o metadata.Options) error {
	call := "matcher"
	if o != (metadata.Options{}) {
		call = fmt.Sprintf("matcher %+v", o)
	}
	f.rec.add(ctx, call)
	return f.err
}

func (f *fakeMatcher) OnFinish(fn func(context.Context)) { f.after = fn }

type fakeJob struct {
	rec   *recorder
	name  string
	err   error
	after func(context.Context)
}

func (f *fakeJob) Start(ctx context.Context) error {
	f.rec.add(ctx, f.name)
	return f.err
}

func (f *fakeJob) OnFinish(fn func(context.Context)) { f.after = fn }

type fakes struct {
	rec     recorder
	log     bytes.Buffer
	scanner fakeScanner
	matcher fakeMatcher
	artwork, info,
	files, covers fakeJob
	jobs jobs
}

// newFakes returns jobs made of fakes, on a server context named "server".
func newFakes() *fakes {
	f := &fakes{}
	f.scanner.rec = &f.rec
	f.matcher.rec = &f.rec
	f.artwork = fakeJob{rec: &f.rec, name: "artwork"}
	f.info = fakeJob{rec: &f.rec, name: "artistInfo"}
	f.files = fakeJob{rec: &f.rec, name: "artistFiles"}
	f.covers = fakeJob{rec: &f.rec, name: "coverCheck"}
	log := slog.New(slog.NewTextHandler(&f.log, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return a
		},
	}))
	f.jobs = jobs{
		ctx: named("server"), log: log,
		scanner: &f.scanner, matcher: &f.matcher, artwork: &f.artwork, artistInfo: &f.info, artistFiles: &f.files, coverCheck: &f.covers,
	}
	return f
}

func (f *fakes) check(t *testing.T, log string, calls ...string) {
	t.Helper()
	if got := f.rec.take(); !slices.Equal(got, calls) {
		t.Errorf("calls = %q, want %q", got, calls)
	}
	if got := f.log.String(); got != log {
		t.Errorf("log = %q, want %q", got, log)
	}
	f.log.Reset()
}

func errorLine(msg string) string {
	return fmt.Sprintf("level=ERROR msg=%q err=boom\n", msg)
}

var errBoom = errors.New("boom")

func TestScanLoopOnStart(t *testing.T) {
	chain := []string{"scan full=false loop", "matcher loop", "artistFiles server", "coverCheck loop"}
	tests := []struct {
		name  string
		err   error
		log   string
		calls []string
	}{
		{"successful scan", nil, "", chain},
		{"scan already running", scanner.ErrRunning, "", chain[:1]},
		{"failed scan", errBoom, errorLine("library scan failed"), chain[:1]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakes()
			f.scanner.err = tt.err
			f.jobs.scanLoop(named("loop"), config.Config{ScanOnStart: true})
			f.check(t, tt.log, tt.calls...)
		})
	}
}

func TestScanLoopDisabled(t *testing.T) {
	f := newFakes()
	f.jobs.scanLoop(named("loop"), config.Config{})
	f.check(t, "")
}

func TestScanLoopPeriodic(t *testing.T) {
	f := newFakes()
	ctx, cancel := context.WithTimeout(named("loop"), 10*time.Second)
	defer cancel()
	scans := 0
	f.scanner.run = func() error {
		scans++
		switch {
		case scans == 2:
			cancel()
		case scans > 2: // the ticker may win over the cancelled context
			return scanner.ErrRunning
		}
		return nil
	}
	f.jobs.scanLoop(ctx, config.Config{ScanInterval: time.Millisecond})
	chain := []string{"scan full=false loop", "matcher loop", "artistFiles server", "coverCheck loop"}
	want := slices.Concat(chain, chain)
	got := f.rec.take()
	for len(got) > len(want) && got[len(got)-1] == chain[0] {
		got = got[:len(got)-1]
	}
	if !slices.Equal(got, want) {
		t.Errorf("calls = %q, want %q", got, want)
	}
	f.check(t, "")
}

func TestScanDir(t *testing.T) {
	tests := []struct {
		name   string
		match  bool
		reread bool
		calls  []string
	}{
		{"after an import", true, false, []string{"scanPath dir call", "matcher call", "artistFiles server"}},
		{"after an import, reread", true, true, []string{"rescanPath dir call", "matcher call", "artistFiles server"}},
		{"after a cleanup", false, false, []string{"scanPath dir call", "artistFiles server"}},
		{"after a cleanup, reread", false, true, []string{"rescanPath dir call", "artistFiles server"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakes()
			scan := f.jobs.scanDir(tt.match)
			if err := scan(named("call"), "dir", tt.reread); err != nil {
				t.Fatal(err)
			}
			f.check(t, "", tt.calls...)

			// A failed scan is returned as it is and nothing follows.
			f.scanner.err = scanner.ErrRunning
			err := scan(named("call"), "dir", tt.reread)
			if !errors.Is(err, scanner.ErrRunning) || err.Error() != scanner.ErrRunning.Error() {
				t.Errorf("err = %v, want %v", err, scanner.ErrRunning)
			}
			f.check(t, "", tt.calls[:1]...)
		})
	}
}

func TestConnect(t *testing.T) {
	f := newFakes()
	f.jobs.connect()
	f.check(t, "")

	// A scan started by hand is followed by the same jobs as a periodic one.
	f.scanner.after(named("hook"))
	f.check(t, "", "matcher hook", "artistFiles server", "coverCheck hook")

	f.matcher.after(named("hook"))
	f.check(t, "", "artwork hook")

	f.artwork.after(named("hook"))
	f.check(t, "", "artistInfo hook", "coverCheck hook")

	f.info.after(named("hook"))
	f.check(t, "", "artistFiles server")
}

// Each start logs its errors, except that the job is running already or is
// offline, and what comes after it in the chain is started either way.
func TestStartErrors(t *testing.T) {
	tests := []struct {
		name    string
		job     func(f *fakes) *error
		trigger func(f *fakes)
		calls   []string
		silent  []error
		message string
	}{
		{
			"matcher", func(f *fakes) *error { return &f.matcher.err },
			func(f *fakes) { f.jobs.scanLoop(named("loop"), config.Config{ScanOnStart: true}) },
			[]string{"scan full=false loop", "matcher loop", "artistFiles server", "coverCheck loop"},
			[]error{metadata.ErrRunning, metadata.ErrOffline}, "metadata matching failed to start",
		},
		{
			"matcher after a scan by hand", func(f *fakes) *error { return &f.matcher.err },
			func(f *fakes) { f.scanner.after(named("hook")) },
			[]string{"matcher hook", "artistFiles server", "coverCheck hook"},
			[]error{metadata.ErrRunning, metadata.ErrOffline}, "metadata matching failed to start",
		},
		{
			"matcher after an import", func(f *fakes) *error { return &f.matcher.err },
			func(f *fakes) {
				if err := f.jobs.scanDir(true)(named("call"), "dir", false); err != nil {
					f.jobs.log.Error("scan", "err", err)
				}
			},
			[]string{"scanPath dir call", "matcher call", "artistFiles server"},
			[]error{metadata.ErrRunning, metadata.ErrOffline}, "metadata matching failed to start",
		},
		{
			"artwork", func(f *fakes) *error { return &f.artwork.err },
			func(f *fakes) { f.matcher.after(named("hook")) },
			[]string{"artwork hook"},
			[]error{artwork.ErrRunning, artwork.ErrOffline}, "artwork job failed to start",
		},
		{
			"artist info", func(f *fakes) *error { return &f.info.err },
			func(f *fakes) { f.artwork.after(named("hook")) },
			[]string{"artistInfo hook", "coverCheck hook"},
			[]error{artistinfo.ErrRunning, artistinfo.ErrOffline}, "artist info job failed to start",
		},
		{
			"artist files", func(f *fakes) *error { return &f.files.err },
			func(f *fakes) { f.info.after(named("hook")) },
			[]string{"artistFiles server"},
			[]error{artistfiles.ErrRunning}, "artist files job failed to start",
		},
		{
			"cover check", func(f *fakes) *error { return &f.covers.err },
			func(f *fakes) { f.artwork.after(named("hook")) },
			[]string{"artistInfo hook", "coverCheck hook"},
			[]error{covercheck.ErrRunning}, "cover check failed to start",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakes()
			f.jobs.connect()
			for _, err := range tt.silent {
				*tt.job(f) = err
				tt.trigger(f)
				f.check(t, "", tt.calls...)
			}
			*tt.job(f) = errBoom
			tt.trigger(f)
			f.check(t, errorLine(tt.message), tt.calls...)
		})
	}
}
