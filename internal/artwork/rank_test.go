package artwork

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func ptr(b bool) *bool { return &b }

func TestLogoStatus(t *testing.T) {
	cases := []struct {
		text string
		want *bool
	}{
		{"", nil},
		{"deluxe edition", nil},
		// Words about the edition say nothing about the picture.
		{"clean", nil},
		{"Clean Version", nil},
		{"edited", nil},
		{"censored", nil},
		{"explicit", nil},
		{"uncensored", nil},
		{"explicit content", nil},
		{"no content warning", nil},
		{"with content warning", nil},
		{"non-explicit", nil},
		{"with Parental Advisory logo", ptr(false)},
		{"parental advisory", ptr(false)},
		{"Parental Advisory Explicit Content", ptr(false)},
		{"mit Parental Advisory", ptr(false)},
		{"front with advisory sticker", ptr(false)},
		{"advisory label", ptr(false)},
		{"advisory", nil},
		{"PA", ptr(false)},
		{"front cover with PA logo", ptr(false)},
		{"front (PA)", ptr(false)},
		{"pa", nil}, // only the upper-case marker counts
		{"no PA", ptr(true)},
		{"without PA", ptr(true)},
		{"ohne PA", ptr(true)},
		{"no parental advisory", ptr(true)},
		{"Clean / No Parental Advisory", ptr(true)},
		{"without parental advisory", ptr(true)},
		{"without the Parental Advisory logo", ptr(true)},
		{"ohne Parental Advisory", ptr(true)},
		{"sans Parental Advisory", ptr(true)},
		{"sin parental advisory", ptr(true)},
		{"senza parental advisory", ptr(true)},
		{"zonder Parental Advisory", ptr(true)},
		{"no advisory sticker", ptr(true)},
		{"front with PA, back without PA", nil}, // contradictory
	}
	for _, c := range cases {
		got := LogoStatus(c.text)
		if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("LogoStatus(%q) = %v, want %v", c.text, show(got), show(c.want))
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

func TestLogoOfCommentWins(t *testing.T) {
	if got := LogoOf("with PA", "no PA"); got == nil || !*got {
		t.Errorf("comment should override: %v", show(got))
	}
	if got := LogoOf("no parental advisory", "scan of the sleeve"); got == nil || !*got {
		t.Errorf("neutral comment keeps the release verdict: %v", show(got))
	}
	if got := LogoOf("clean", "explicit"); got != nil {
		t.Errorf("editions say nothing: %v", show(got))
	}
}

func TestEditedOf(t *testing.T) {
	for _, c := range []struct {
		dis, comment string
		want         bool
	}{
		{"clean", "", true}, {"edited", "", true}, {"", "censored", true}, {"explicit", "clean", true},
		{"clean", "explicit", false}, {"explicit", "", false}, {"", "", false},
	} {
		if got := editedOf(c.dis, c.comment); got != c.want {
			t.Errorf("editedOf(%q, %q) = %v", c.dis, c.comment, got)
		}
	}
}

func TestRankEditedOnlyBreaksTies(t *testing.T) {
	cs := []Candidate{
		{ID: "logo-edited", Clean: ptr(false), edited: true},
		{ID: "unknown-mine", Mine: true},
		{ID: "unknown-edited", edited: true},
		{ID: "free", Clean: ptr(true)},
		{ID: "free-edited", Clean: ptr(true), edited: true},
		{ID: "logo", Clean: ptr(false), Mine: true},
	}
	Rank(cs)
	want := []string{"free-edited", "free", "unknown-edited", "unknown-mine", "logo-edited", "logo"}
	if got := ids(cs); !slices.Equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
	// It replaces no local cover.
	if d := Decide(PrefClean, true, "", []Candidate{{ID: "e", edited: true}}); d.Kind != KeepLocal {
		t.Errorf("edited edition replaced the local cover: %+v", d)
	}
	// And it is not part of the JSON.
	b, err := json.Marshal(Candidate{ID: "e", edited: true})
	if err != nil || strings.Contains(string(b), "edited") || !strings.Contains(string(b), `"clean":null`) {
		t.Errorf("json: %s %v", b, err)
	}
}

// A release group modelled on Kendrick Lamar's "DAMN.": several editions,
// some saying something about the logo, some only about the edition.
func damn() []Candidate {
	mk := func(id, status, date, dis, comment string, width int, approved bool) Candidate {
		return Candidate{ID: id, Source: SourceCAA, Status: status, Date: date, Disambiguation: dis, Comment: comment,
			Width: width, Approved: approved, Clean: LogoOf(dis, comment), edited: editedOf(dis, comment)}
	}
	return []Candidate{
		mk("us-explicit", "Official", "2017-04-14", "explicit", "", 1200, true),
		mk("us-plain", "Official", "2017-04-14", "", "", 1200, true),
		mk("us-warning", "Official", "2017-04-14", "with Parental Advisory", "", 1200, true),
		mk("us-clean", "Official", "2017-04-14", "clean", "", 1200, true),
		mk("de-nopa", "Official", "2017-04-21", "no parental advisory", "", 500, false),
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

func TestRankLogoFreeWins(t *testing.T) {
	cs := damn()
	Rank(cs)
	want := []string{"de-nopa", "us-clean", "us-explicit", "us-plain", "jp-promo", "us-warning"}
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

	// No logo beats the user's own release.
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
	// A logo is last, even with everything else in its favour.
	exp := base("exp")
	exp.Clean = ptr(false)
	exp.Mine = true
	if got := order(exp, base("plain")); got[0] != "plain" {
		t.Errorf("logo last: %v", got)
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
	offered := []Candidate{plain, {ID: "cur", URL: "http://x/cur.jpg"}, {ID: "pa", URL: "http://x/pa.jpg", Clean: ptr(false)}}
	caa := func(id, url string) []Candidate {
		return []Candidate{{ID: id, Source: SourceCAA, ReleaseMBID: "r1", URL: url}}
	}
	listed := caa("l", "http://x/release/r1/7-1200.jpg")
	redirected := caa("r", "http://x/release/r1/front-1200")

	cases := []struct {
		name   string
		pref   Preference
		local  bool
		ranked []Candidate
		kind   Kind
		id     string
		// current is the URL of the cover chosen before.
		current string
	}{
		{"local keeps local", PrefLocal, true, ranked, KeepLocal, "", ""},
		{"local without cover", PrefLocal, false, ranked, KeepNone, "", ""},
		{"fill keeps local", PrefFill, true, ranked, KeepLocal, "", ""},
		{"fill takes best online", PrefFill, false, ranked, UseOnline, "c", ""},
		{"fill without anything", PrefFill, false, nil, KeepNone, "", ""},
		{"clean replaces local", PrefClean, true, ranked, UseOnline, "c", ""},
		{"clean keeps local if nothing is clean", PrefClean, true, noClean, KeepLocal, "", ""},
		{"clean without local takes best", PrefClean, false, noClean, UseOnline, "p", ""},
		{"clean without anything", PrefClean, false, nil, KeepNone, "", ""},
		{"clean keeps the current cover", PrefClean, true, offered, UseOnline, "cur", "http://x/cur.jpg"},
		{"a logo-free cover beats the current one", PrefClean, true, append([]Candidate{clean}, offered...), UseOnline, "c", "http://x/cur.jpg"},
		{"current cover no longer offered", PrefClean, true, offered, KeepLocal, "", "http://x/gone.jpg"},
		{"current cover has the logo", PrefClean, true, offered, KeepLocal, "", "http://x/pa.jpg"},
		{"fill goes back to local", PrefFill, true, offered, KeepLocal, "", "http://x/cur.jpg"},
		{"redirect url stored, image list read now", PrefClean, true, listed, UseOnline, "l", "http://x/release/r1/front-1200"},
		{"image url stored, redirect offered now", PrefClean, true, redirected, UseOnline, "r", "http://x/release/r1/7-1200.jpg"},
		{"another image of the release", PrefClean, true, listed, KeepLocal, "", "http://x/release/r1/8-1200.jpg"},
		{"redirect url of another release", PrefClean, true, listed, KeepLocal, "", "http://x/release/r2/front-1200"},
	}
	for _, c := range cases {
		d := Decide(c.pref, c.local, c.current, c.ranked)
		if d.Kind != c.kind || d.Candidate.ID != c.id {
			t.Errorf("%s: got kind %d id %q", c.name, d.Kind, d.Candidate.ID)
		}
	}
	if _, err := ParsePreference("nope"); err == nil {
		t.Error("bad preference accepted")
	}
}
