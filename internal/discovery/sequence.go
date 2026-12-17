package discovery

import (
	"sort"
)

// Diversity rules of the sequencer.
const (
	// window: in any run of this many tracks one artist appears at most
	// perArtist times, the seed artist of an artist radio seedArtistMax times.
	window        = 8
	perArtist     = 2
	seedArtistMax = 3
	// startPool: the first track of an artist radio is one of this many best known ones.
	startPool = 3
)

// sequence orders the scored candidates: best first, but never the same
// artist twice in a row and at most perArtist tracks per artist in any
// window of tracks. Song radios start with the seed track, artist radios
// with one of the artist's best known tracks. prev is the artist of the
// track the batch continues after (0 if none).
func (e *Engine) sequence(sc *seedCtx, o Options, cands map[int64]*cand, prev int64) []*cand {
	list := make([]*cand, 0, len(cands))
	for _, c := range cands {
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].score != list[j].score {
			return list[i].score > list[j].score
		}
		return list[i].id < list[j].id
	})

	var out []*cand
	var hist []int64 // artists of the tracks so far, oldest first
	if prev != 0 {
		hist = append(hist, prev)
	}
	placed := map[int64]bool{}
	push := func(c *cand) {
		out = append(out, c)
		hist = append(hist, c.artistID)
		placed[c.id] = true
	}

	if sc.kind == KindTrack && !contains(o.Exclude, sc.trackID) {
		seed := &cand{id: sc.trackID, artistID: sc.artistID, isSeed: true}
		push(seed)
	}
	if sc.kind == KindArtist {
		if c := e.startTrack(sc, list, prev); c != nil {
			push(c)
		}
	}

	limitFor := func(artist int64) int {
		if sc.kind == KindArtist && artist == sc.artistID {
			return seedArtistMax
		}
		return perArtist
	}
	fits := func(c *cand, strict bool) bool {
		if n := len(hist); n > 0 && hist[n-1] == c.artistID {
			return false
		}
		if !strict {
			return true
		}
		count := 0
		for i := max(0, len(hist)-(window-1)); i < len(hist); i++ {
			if hist[i] == c.artistID {
				count++
			}
		}
		return count < limitFor(c.artistID)
	}
	for len(out) < o.Limit {
		var pick *cand
		for _, c := range list {
			if !placed[c.id] && fits(c, true) {
				pick = c
				break
			}
		}
		if pick == nil { // too few artists for the window rule: keep only "not back to back"
			for _, c := range list {
				if !placed[c.id] && fits(c, false) {
					pick = c
					break
				}
			}
		}
		if pick == nil { // a library with one artist: nothing to vary
			for _, c := range list {
				if !placed[c.id] {
					pick = c
					break
				}
			}
		}
		if pick == nil {
			break
		}
		push(pick)
	}
	return out
}

// startTrack picks the first track of an artist radio: one of the three best
// known tracks of the artist (most played by the person, liked, then most
// listened to on ListenBrainz).
func (e *Engine) startTrack(sc *seedCtx, list []*cand, prev int64) *cand {
	var own []*cand
	for _, c := range list {
		if c.artistID == sc.artistID && c.sameArtist {
			own = append(own, c)
		}
	}
	if len(own) == 0 || prev == sc.artistID {
		return nil
	}
	sort.SliceStable(own, func(i, j int) bool {
		a, b := own[i], own[j]
		if a.plays != b.plays {
			return a.plays > b.plays
		}
		if a.liked != b.liked {
			return a.liked
		}
		return listensOf(a) > listensOf(b)
	})
	n := min(startPool, len(own))
	return own[int(e.jitter()*float64(n))%n]
}

func listensOf(c *cand) int64 {
	if c.listens == nil {
		return 0
	}
	return *c.listens
}

func contains(l []int64, id int64) bool {
	for _, x := range l {
		if x == id {
			return true
		}
	}
	return false
}
