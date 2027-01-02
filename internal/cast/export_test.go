package cast

import (
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/library"
)

// HubRig is a manager with a fake Chromecast ("fake"), for the tests of hub
// players, which are outside this package to use the real client.
type HubRig struct {
	Manager *Manager
	Advance func(time.Duration) // the manager's clock
	Plays   func() []library.Play
	// CastLoads counts what the Chromecast was told to load.
	CastLoads func() int
}

// NewHubRig makes a rig; tweak changes its options.
func NewHubRig(t *testing.T, tweak func(o *Options)) HubRig {
	r := newRig(t, func(o *Options, _ *fake) { tweak(o) })
	return HubRig{Manager: r.m, Advance: r.clock.add, Plays: r.plays.all, CastLoads: func() int { return len(r.f.view().Loads) }}
}

// SampleItems are songs of 200 seconds with the keys 100, 101, ...
func SampleItems(n int) []Item { return items(n) }
