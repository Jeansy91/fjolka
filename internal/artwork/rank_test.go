package artwork

import (
	"slices"
	"testing"
)

func ptr(b bool) *bool { return &b }

func TestCleanStatus(t *testing.T) {
	cases := []struct {
		text string
		want *bool
	}{
		{"", nil},
		{"deluxe edition", nil},
		{"clean", ptr(true)},
		{"Clean Version", ptr(true)},
		{"edited", ptr(true)},
		{"censored", ptr(true)},
		{"no content warning", ptr(true)},
		{"No Content Warning", ptr(true)},
		{"without parental advisory", ptr(true)},
		{"non-explicit", ptr(true)},
		{"sans avertissement", ptr(true)},
		{"bereinigte Version, bereinigt", ptr(true)},
		{"versión limpia, limpio", ptr(true)},
		{"explicit", ptr(false)},
		{"Explicit Version", ptr(false)},
		{"with content warning", ptr(false)},
		{"with Parental Advisory logo", ptr(false)},
		{"parental advisory", ptr(false)},
		{"mit Parental Advisory", ptr(false)},
		{"explizit", ptr(false)},
		{"PA", ptr(false)},
		{"front cover with PA logo", ptr(false)},
		{"front (PA)", ptr(false)},
		{"pa", nil},      // only the upper-case marker counts
		{"cleaner", nil}, // whole words only
		{"unedited", nil},
		{"clean, explicit", nil}, // contradictory
		{"clean (not explicit)", ptr(true)},
		{"Clean / No Parental Advisory", ptr(true)},
	}
	for _, c := range cases {
		got := CleanStatus(c.text)
		if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("CleanStatus(%q) = %v, want %v", c.text, show(got), show(c.want))
		}
	}
}

func show(b *bool) string {
	if b == nil {
		return "nil"
	}
	if *b {
		return "true"
	}
	return "false"
}

func TestCleanOfCommentWins(t *testing.T) {
	if got := CleanOf("explicit", "clean back"); got == nil || !*got {
		t.Errorf("comment should override: %v", show(got))
	}
	if got := CleanOf("clean", "scan of the sleeve"); got == nil || !*got {
		t.Errorf("neutral comment keeps the release verdict: %v", show(got))
	}
	if got := CleanOf("", ""); got != nil {
		t.Errorf("nothing known: %v", show(got))
	}
}

// A release group modelled on Kendrick Lamar's "DAMN.": several editions
// whose disambiguation says whether they are clean or explicit.
func damn() []Candidate {
	mk := func(id, status, date, dis, comment string, width int, approved bool) Candidate {
		return Candidate{ID: id, Source: SourceCAA, Status: status, Date: date, Disambiguation: dis, Comment: comment,
			Width: width, Approved: approved, Clean: CleanOf(dis, comment)}
	}
	return []Candidate{
		mk("us-explicit", "Official", "2017-04-14", "explicit", "", 1200, true),
		mk("us-plain", "Official", "2017-04-14", "", "", 1200, true),
		mk("us-warning", "Official", "2017-04-14", "with content warning", "", 1200, true),
		mk("us-clean", "Official", "2017-04-14", "clean", "", 1200, true),
		mk("de-nocw", "Official", "2017-04-21", "no content warning", "", 500, false),
		mk("jp-promo", "Promotion", "2017-05-01", "", "", 1200, true),
	}
}

func ids(cs []Candidate) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.ID)
	}
	return out
}

func TestRankCleanWins(t *testing.T) {
	cs := damn()
	Rank(cs)
	want := []string{"us-clean", "de-nocw", "us-plain", "jp-promo", "us-explicit", "us-warning"}
	if got := ids(cs); !slices.Equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}

func TestRankIsIndependentOfInputOrder(t *testing.T) {
	a := damn()
	b := damn()
	slices.Reverse(b)
	Rank(a)
	Rank(b)
	if !slices.Equal(ids(a), ids(b)) {
		t.Errorf("%v != %v", ids(a), ids(b))
	}
}

func TestRankTieBreaks(t *testing.T) {
	base := func(id string) Candidate {
		return Candidate{ID: id, Source: SourceCAA, Status: "Official", Date: "2017-04-14", Width: 1200, Approved: true}
	}
	order := func(cs ...Candidate) []string { Rank(cs); return ids(cs) }

	// Clean beats the user's own release.
	mine := base("mine")
	mine.Mine = true
	clean := base("clean")
	clean.Clean = ptr(true)
	if got := order(mine, clean); got[0] != "clean" {
		t.Errorf("clean first: %v", got)
	}
	// The user's own release wins among equals.
	a, b := base("a"), base("b")
	b.Mine = true
	if got := order(a, b); got[0] != "b" {
		t.Errorf("own release: %v", got)
	}
	// Official before promotional.
	promo := base("promo")
	promo.Status = "Promotion"
	off := base("off")
	off.Date = "2020"
	if got := order(promo, off); got[0] != "off" {
		t.Errorf("official: %v", got)
	}
	// Approved before unapproved, then larger, then earlier.
	un := base("unapproved")
	un.Approved = false
	if got := order(un, base("ok")); got[0] != "ok" {
		t.Errorf("approved: %v", got)
	}
	small := base("small")
	small.Width = 500
	if got := order(small, base("big")); got[0] != "big" {
		t.Errorf("size: %v", got)
	}
	late, early := base("late"), base("early")
	late.Date, early.Date = "2019-01-01", "2017-01-01"
	nodate := base("nodate")
	nodate.Date = ""
	if got := order(nodate, late, early); !slices.Equal(got, []string{"early", "late", "nodate"}) {
		t.Errorf("date: %v", got)
	}
	// Explicit is last, even with everything else in its favour.
	exp := base("exp")
	exp.Clean = ptr(false)
	exp.Mine = true
	if got := order(exp, base("plain")); got[0] != "plain" {
		t.Errorf("explicit last: %v", got)
	}
	// fanart.tv is neutral: after Cover Art Archive images of the same tier.
	fan := Candidate{ID: "fan", Source: SourceFanart, Likes: 9}
	if got := order(fan, base("caa")); got[0] != "caa" {
		t.Errorf("fanart: %v", got)
	}
	fan2 := Candidate{ID: "fan2", Source: SourceFanart, Likes: 3}
	if got := order(fan2, fan); got[0] != "fan" {
		t.Errorf("likes: %v", got)
	}
}

func TestDecide(t *testing.T) {
	clean := Candidate{ID: "c", Clean: ptr(true)}
	plain := Candidate{ID: "p"}
	explicit := Candidate{ID: "e", Clean: ptr(false)}
	ranked := []Candidate{clean, plain, explicit}
	noClean := []Candidate{plain, explicit}

	cases := []struct {
		name   string
		pref   Preference
		local  bool
		ranked []Candidate
		kind   Kind
		id     string
	}{
		{"local keeps local", PrefLocal, true, ranked, KeepLocal, ""},
		{"local without cover", PrefLocal, false, ranked, KeepNone, ""},
		{"fill keeps local", PrefFill, true, ranked, KeepLocal, ""},
		{"fill takes best online", PrefFill, false, ranked, UseOnline, "c"},
		{"fill without anything", PrefFill, false, nil, KeepNone, ""},
		{"clean replaces local", PrefClean, true, ranked, UseOnline, "c"},
		{"clean keeps local if nothing is clean", PrefClean, true, noClean, KeepLocal, ""},
		{"clean without local takes best", PrefClean, false, noClean, UseOnline, "p"},
		{"clean without anything", PrefClean, false, nil, KeepNone, ""},
	}
	for _, c := range cases {
		d := Decide(c.pref, c.local, c.ranked)
		if d.Kind != c.kind || d.Candidate.ID != c.id {
			t.Errorf("%s: got kind %d id %q", c.name, d.Kind, d.Candidate.ID)
		}
	}
	if _, err := ParsePreference("nope"); err == nil {
		t.Error("bad preference accepted")
	}
}
