package similarity

import "testing"

func TestFinishEdges(t *testing.T) {
	self := artistRow{id: 1, name: "Björk", mbid: mbBjork}
	mk := func(mbid, name string, score float64) edge {
		e, ok := newEdge(mbid, name, score)
		if !ok {
			t.Fatalf("no edge for %q", name)
		}
		return e
	}
	got := finishEdges([]edge{
		mk(mbRadiohead, "Radiohead", 30), mk(mbSigurRos, "Sigur Rós", 60), mk("", "Portishead", 15),
		mk("", "portishead", 45), mk(mbBjork, "Björk", 100), mk("", "BJORK", 100), mk("not-an-id", "Múm", 6),
	}, self, 4)
	// Self (by ID and by name) and the duplicate are gone, best first, relative to the best.
	if len(got) != 4 || got[0].name != "Sigur Rós" || got[0].score != 1 || got[1].key != "portishead" || got[1].score != 0.75 ||
		got[2].key != mbRadiohead || got[3].key != "mum" || got[3].mbid != "" {
		t.Errorf("got %+v", got)
	}
	// Scores that are all zero fall back to the rank.
	got = finishEdges([]edge{mk("", "A", 0), mk("", "B", 0)}, self, 10)
	if len(got) != 2 || got[0].score != 1 || got[1].score != 0.5 {
		t.Errorf("rank fallback: %+v", got)
	}
	if finishEdges(nil, self, 10) != nil {
		t.Error("empty list")
	}
	if _, ok := newEdge("", "  ", 1); ok {
		t.Error("edge without identity")
	}
}
