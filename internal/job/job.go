// Package job lets a task run only once at a time, in the background or in the
// caller's goroutine. Status, progress and logging stay with the task.
package job

import "sync/atomic"

// Runner holds the "running" flag of one task. The zero value is ready to use.
// The busy error passed to Start and Run is returned when the flag is taken.
type Runner struct {
	running atomic.Bool
}

// Running reports whether the flag is taken.
func (r *Runner) Running() bool { return r.running.Load() }

// TryAcquire takes the flag without running anything and reports whether it
// was free. Give it back with Release.
func (r *Runner) TryAcquire() bool { return r.running.CompareAndSwap(false, true) }

// Release frees the flag taken with TryAcquire.
func (r *Runner) Release() { r.running.Store(false) }

// Run calls fn in the caller's goroutine while holding the flag and returns
// its error. The flag is released even if fn panics.
func (r *Runner) Run(busy error, fn func() error) error {
	if !r.TryAcquire() {
		return busy
	}
	defer r.Release()
	return fn()
}

// Start calls fn in a new goroutine while holding the flag. A function that fn
// returns is called in the same goroutine after the flag has been released, so
// it may start the task again; fn returns nil if there is nothing to follow.
func (r *Runner) Start(busy error, fn func() (then func())) error {
	if !r.TryAcquire() {
		return busy
	}
	go func() {
		then := func() func() {
			defer r.Release()
			return fn()
		}()
		if then != nil {
			then()
		}
	}()
	return nil
}
