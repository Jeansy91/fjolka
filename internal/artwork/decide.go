package artwork

import "fmt"

// Preference says which covers the server uses.
type Preference string

const (
	// PrefLocal uses only covers from the music folder.
	PrefLocal Preference = "local"
	// PrefFill uses local covers and looks online only for albums without one.
	PrefFill Preference = "fill"
	// PrefClean prefers an online cover when one is marked clean, otherwise
	// keeps the local cover, otherwise takes the best online cover.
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
// has a cover.
//
//   - local: never online.
//   - fill: the local cover if there is one, else the best online candidate.
//   - clean: the best candidate marked clean; otherwise the local cover;
//     otherwise the best online candidate.
func Decide(pref Preference, hasLocal bool, ranked []Candidate) Decision {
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
			return local()
		}
		return best()
	}
}
