package artistinfo

import (
	"context"
	"testing"
)

// Libraries whose information is fresh get the names looked up, once per ID,
// and rows that turn out to be one artist are merged.
func TestJobLooksUpNames(t *testing.T) {
	e := newEnv(t, "")
	ctx := context.Background()
	const mbGone = "33333333-3333-4333-8333-333333333333"
	old := e.artist(t, "Eskimo Callboy", mbCallboy, false)
	current := e.artist(t, "Electric Callboy", mbCallboy, false)
	gone := e.artist(t, "Gone", mbGone, false)
	broken := e.artist(t, "Broken", mbBroken, false)
	// A featured artist without albums, on its own: not looked up.
	e.artist(t, "Guest", mbNobody, true)
	for _, id := range []int64{old, current, gone, broken} {
		if _, err := e.pool.Exec(ctx, `INSERT INTO artist_info (artist_id) VALUES ($1)`, id); err != nil {
			t.Fatal(err)
		}
	}
	scalar := func(q string, args ...any) (n int64) {
		t.Helper()
		if err := e.pool.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	st, err := e.svc.Status(ctx)
	if err != nil || st.Artists.Pending != 3 {
		t.Errorf("pending before: %+v %v", st.Artists, err)
	}

	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	if e.count("/mb/ws/2/artist/"+mbCallboy) != 1 || e.count("/mb/ws/2/artist/"+mbNobody) != 0 || e.count("/wp/") != 0 {
		t.Errorf("requests: %v", e.hits)
	}
	if got := scalar(`SELECT coalesce(merged_into, 0) FROM artists WHERE id = $1`, old); got != current {
		t.Errorf("merged into %d, want %d", got, current)
	}
	// An unknown ID counts as looked up, a failure doesn't.
	if scalar(`SELECT count(*) FROM artist_names_checked`) != 2 || scalar(`SELECT count(*) FROM artist_names_checked WHERE mbid = $1`, mbBroken) != 0 {
		t.Error("wrong IDs marked as checked")
	}
	st, err = e.svc.Status(ctx)
	if err != nil || st.Queued != 3 || st.Processed != 3 || st.Failed != 1 || st.Artists.Pending != 1 {
		t.Errorf("status: %+v %v", st, err)
	}

	callboy, goneHits := e.count("/mb/ws/2/artist/"+mbCallboy), e.count("/mb/ws/2/artist/"+mbGone)
	e.brokenFixed = true
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	if e.count("/mb/ws/2/artist/"+mbCallboy) != callboy || e.count("/mb/ws/2/artist/"+mbGone) != goneHits {
		t.Error("looked up again")
	}
	if scalar(`SELECT count(*) FROM artist_names_checked`) != 3 {
		t.Error("the failed ID was not taken up again")
	}
}

// A new library gets the names with the answer it fetches anyway.
func TestJobSavesNamesWithTheInformation(t *testing.T) {
	e := newEnv(t, "")
	e.artist(t, "Electric Callboy", mbCallboy, false)
	if err := e.run(t); err != nil {
		t.Fatal(err)
	}
	if n := e.count("/mb/ws/2/artist/" + mbCallboy); n != 1 {
		t.Errorf("requests = %d", n)
	}
	var keys string
	if err := e.pool.QueryRow(context.Background(), `SELECT alt_keys FROM artists`).Scan(&keys); err != nil || keys != "eskimo callboy" {
		t.Errorf("alt_keys = %q %v", keys, err)
	}
}
