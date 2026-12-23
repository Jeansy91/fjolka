package artwork

import (
	"fmt"
	"strings"
)

// Preference says which covers the server uses.
type Preference string

const (
	// PrefLocal uses only covers from the music folder.
	PrefLocal Preference = "local"
	// PrefFill uses local covers and looks online only for albums without one.
	PrefFill Preference = "fill"
	// PrefClean prefers an online cover known to have no Parental Advisory
	// logo, otherwise keeps the local cover, otherwise takes the best online
	// cover.
	PrefClean Preference = "clean"
)

// DefaultPreference is used until an admin chooses.
const DefaultPreference = PrefClean

// ParsePreference validates a preference name.
func ParsePreference(s string) (Preference, error) {
	switch p := Preference(s); p {
	case PrefLocal, PrefFill, PrefClean:
		return p, nil
	}
	return "", fmt.Errorf("preference must be local, fill or clean")
}

// Kind is what Decide chose.
type Kind int

const (
	// KeepNone: no cover from anywhere.
	KeepNone Kind = iota
	// KeepLocal: the cover from the music folder.
	KeepLocal
	// UseOnline: an online candidate.
	UseOnline
)

// Decision is the outcome of Decide.
type Decision struct {
	Kind Kind
	// Candidate is set for UseOnline.
	Candidate Candidate
}

// Decide picks the cover of an album automatically. ranked holds the online
// candidates, best first (see Rank); hasLocal says whether the music folder
// has a cover; current is the image URL (albums.art_url) of the online cover
// an earlier automatic run chose, "" if there is none.
//
//   - local: never online.
//   - fill: the local cover if there is one, else the best online candidate.
//   - clean: the best candidate known to have no logo; otherwise the current
//     online cover, if it is still offered and not known to have the logo;
//     otherwise the local cover; otherwise the best online candidate.
//
// Keeping the current cover stops a later look from going back to the local
// one, which may well carry the logo.
func Decide(pref Preference, hasLocal bool, current string, ranked []Candidate) Decision {
	local := func() Decision {
		if hasLocal {
			return Decision{Kind: KeepLocal}
		}
		return Decision{Kind: KeepNone}
	}
	best := func() Decision {
		if len(ranked) == 0 {
			return Decision{Kind: KeepNone}
		}
		return Decision{Kind: UseOnline, Candidate: ranked[0]}
	}
	switch pref {
	case PrefLocal:
		return local()
	case PrefFill:
		if hasLocal {
			return local()
		}
		return best()
	default:
		for _, c := range ranked {
			if c.Clean != nil && *c.Clean {
				return Decision{Kind: UseOnline, Candidate: c}
			}
		}
		if hasLocal {
			if c, ok := findCurrent(ranked, current); ok && (c.Clean == nil || *c.Clean) {
				return Decision{Kind: UseOnline, Candidate: c}
			}
			return local()
		}
		return best()
	}
}

// findCurrent returns the candidate whose image is the one at url. A Cover Art
// Archive release is also offered by its redirect URL (front-1200) when its
// image list can't be read, so either form of such a pair counts.
func findCurrent(ranked []Candidate, url string) (Candidate, bool) {
	if url == "" {
		return Candidate{}, false
	}
	for _, c := range ranked {
		if c.URL == url {
			return c, true
		}
	}
	for _, c := range ranked {
		if c.Source != SourceCAA || c.ReleaseMBID == "" {
			continue
		}
		dir := "/release/" + c.ReleaseMBID + "/"
		redirect := dir + "front-1200"
		if strings.Contains(c.URL, dir) && strings.Contains(url, dir) &&
			(strings.HasSuffix(c.URL, redirect) || strings.HasSuffix(url, redirect)) {
			return c, true
		}
	}
	return Candidate{}, false
}
