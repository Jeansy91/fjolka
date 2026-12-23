package job

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var errBusy = errors.New("busy")

func wait(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out")
	}
}

func TestRun(t *testing.T) {
	var r Runner
	failed := errors.New("failed")
	err := r.Run(errBusy, func() error {
		if !r.Running() {
			t.Error("not running inside Run")
		}
		if err := r.Run(errBusy, func() error { t.Error("ran twice"); return nil }); !errors.Is(err, errBusy) {
			t.Errorf("second run: %v", err)
		}
		if err := r.Start(errBusy, func() func() { t.Error("started during a run"); return nil }); !errors.Is(err, errBusy) {
			t.Errorf("start during a run: %v", err)
		}
		return failed
	})
	if !errors.Is(err, failed) || r.Running() {
		t.Errorf("run: %v, running %v", err, r.Running())
	}
}

func TestRunReleasesAfterPanic(t *testing.T) {
	var r Runner
	func() {
		defer func() {
			if recover() == nil {
				t.Error("no panic")
			}
		}()
		_ = r.Run(errBusy, func() error { panic("boom") })
	}()
	if r.Running() {
		t.Error("still running")
	}
}

func TestStart(t *testing.T) {
	var r Runner
	block, done := make(chan struct{}), make(chan struct{})
	err := r.Start(errBusy, func() func() {
		<-block
		return func() {
			if r.Running() {
				t.Error("still running in the follow-up")
			}
			close(done)
		}
	})
	if err != nil || !r.Running() {
		t.Fatalf("start: %v, running %v", err, r.Running())
	}
	if err := r.Start(errBusy, func() func() { return nil }); !errors.Is(err, errBusy) {
		t.Errorf("second start: %v", err)
	}
	close(block)
	wait(t, done)

	// Without a follow-up the flag is only released.
	ran := make(chan struct{})
	if err := r.Start(errBusy, func() func() { close(ran); return nil }); err != nil {
		t.Fatal(err)
	}
	wait(t, ran)
}

func TestTryAcquire(t *testing.T) {
	var r Runner
	var won atomic.Int32
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r.TryAcquire() {
				won.Add(1)
			}
		}()
	}
	wg.Wait()
	if won.Load() != 1 || !r.Running() {
		t.Fatalf("%d callers got the flag, running %v", won.Load(), r.Running())
	}
	r.Release()
	if r.Running() || !r.TryAcquire() {
		t.Error("not free after Release")
	}
}
