package artistnames

import (
	"cmp"
	"context"
	"hash/fnv"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

// A credit like "A x B" has an artists row of its own. credit_ids names the
// single artists in it, so that radios and mixes can tell that two credits
// share one.

type creditArtist struct {
	id       int64
	name     string
	key      string
	mbid     string
	tagMBIDs []string
	merged   int64 // merged_into, 0 if none
}

type creditName struct{ mbid, key string }

// ids are the MusicBrainz IDs of the credit: those of the tags, else the one of
// the row.
func (a *creditArtist) ids() []string {
	l := a.tagMBIDs
	if len(l) == 0 && a.mbid != "" {
		l = []string{a.mbid}
	}
	var out []string
	for _, m := range l {
		if m != musicbrainz.VariousArtistsID && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

func (a *creditArtist) placeholder() bool {
	return a.key == "various artists" || a.key == "unknown artist" || a.mbid == musicbrainz.VariousArtistsID
}

// Separators of joint credits in folded names.
var (
	featSep = regexp.MustCompile(`(?:\s+|\s*[(\[]\s*)(?:(?:feat|ft)\.\s*|(?:feat|ft|featuring)\s+)`)
	xSep    = regexp.MustCompile(`\s+(?:x|×|vs\.?)\s+`)
	weakSep = regexp.MustCompile(`\s*[,;&+]\s*|\s+(?:/|and|und|with)\s+`)
	// A band, not a second artist, follows these words: "X & The Y".
	bandWord = regexp.MustCompile(`^(?:the|die|his|her|seine|ihre|band)\b`)
)

type span struct{ from, to int }

// cut returns the parts of s between the matches of re that ok accepts.
func cut(s string, re *regexp.Regexp, ok func(rest string) bool) []span {
	var out []span
	from := 0
	for _, m := range re.FindAllStringIndex(s, -1) {
		if m[0] <= from || m[1] >= len(s) || !ok(s[m[1]:]) {
			continue
		}
		out = append(out, span{from, m[0]})
		from = m[1]
	}
	return append(out, span{from, len(s)})
}

func featParts(s string) []string {
	var out []string
	for _, p := range cut(s, featSep, func(string) bool { return true }) {
		if side := balance(s[p.from:p.to]); side != "" {
			out = append(out, side)
		}
	}
	return out
}

// balance drops brackets that lost their partner by splitting.
func balance(s string) string {
	drop := map[int]bool{}
	var open []int
	for i, r := range s {
		switch r {
		case '(', '[':
			open = append(open, i)
		case ')', ']':
			if len(open) == 0 {
				drop[i] = true
			} else {
				open = open[:len(open)-1]
			}
		}
	}
	for _, i := range open {
		drop[i] = true
	}
	var b strings.Builder
	for i, r := range s {
		if !drop[i] {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

// "Malcolm X & Y" has no " x " separator: a weak one follows.
func xParts(s string) []span {
	return cut(s, xSep, func(rest string) bool {
		m := weakSep.FindStringIndex(" " + rest)
		return m == nil || m[0] > 0
	})
}

func weakParts(s string) []span {
	return cut(s, weakSep, func(rest string) bool { return !bandWord.MatchString(rest) })
}

// joined reports whether a name has a separator at all.
func joined(s string) bool {
	return featSep.MatchString(s) || len(xParts(s)) > 1 || weakSep.MatchString(s)
}

// strongJoined reports whether a name marks a joint credit clearly.
func strongJoined(s string) bool { return featSep.MatchString(s) || len(xParts(s)) > 1 }

// runs joins neighbouring parts of s to the longest known names.
func runs(s string, parts []span, known map[string]bool) []string {
	var out []string
	for i := 0; i < len(parts); {
		j := len(parts) - 1
		for j > i && !known[s[parts[i].from:parts[j].to]] {
			j--
		}
		out = append(out, s[parts[i].from:parts[j].to])
		i = j + 1
	}
	return out
}

// splitWeak splits at "," "&" "and" and the like, which band names contain too:
// only if all parts are known, or one known part has several words.
func splitWeak(s string, known map[string]bool) []string {
	parts := runs(s, weakParts(s), known)
	all, long := true, false
	for _, p := range parts {
		if !known[p] {
			all = false
		} else if strings.Contains(p, " ") {
			long = true
		}
	}
	if len(parts) > 1 && (all || long) {
		return parts
	}
	return []string{s}
}

// splitSide splits one side of a "feat." credit; an unsplittable one is whole.
func splitSide(s string, known map[string]bool) []string {
	if known[s] {
		return []string{s}
	}
	groups := runs(s, xParts(s), known)
	split := len(groups) > 1 && slices.ContainsFunc(groups, func(g string) bool {
		return known[g] || len(splitWeak(g, known)) > 1
	})
	if !split {
		return splitWeak(s, known)
	}
	var out []string
	for _, g := range groups {
		out = append(out, splitWeak(g, known)...)
	}
	return out
}

type resolver struct {
	byID   map[int64]*creditArtist
	byKey  map[string]*creditArtist
	byMBID map[string][]*creditArtist // rows that are the artist of the ID, best first
	alias  map[string]*creditArtist   // rows without an ID that carry a name of the ID
	mbidOf map[string]string          // name -> its only ID in artist_names, "" if several
	named  map[creditName]bool
	known  map[string]bool
}

func newResolver(artists []creditArtist, names []creditName) *resolver {
	r := &resolver{byID: map[int64]*creditArtist{}, byKey: map[string]*creditArtist{},
		byMBID: map[string][]*creditArtist{}, alias: map[string]*creditArtist{},
		mbidOf: map[string]string{}, named: map[creditName]bool{}, known: map[string]bool{}}
	for _, n := range names {
		if n.mbid == musicbrainz.VariousArtistsID {
			continue
		}
		r.named[n] = true
		r.known[n.key] = true
		if m, ok := r.mbidOf[n.key]; ok && m != n.mbid {
			r.mbidOf[n.key] = ""
		} else {
			r.mbidOf[n.key] = n.mbid
		}
	}
	xNames := map[string]int{}
	for i := range artists {
		a := &artists[i]
		r.byID[a.id], r.byKey[a.key] = a, a
		ids := a.ids()
		// A "feat." or " x " row with one ID doesn't stand for that artist.
		if !joined(a.key) || len(ids) == 1 && !strongJoined(a.key) {
			r.known[a.key] = true
		}
		if len(ids) == 1 && (!strongJoined(a.key) || r.named[creditName{ids[0], a.key}]) {
			r.byMBID[ids[0]] = append(r.byMBID[ids[0]], a)
		}
		if sides := featParts(a.key); len(sides) > 1 {
			for _, s := range sides {
				if !joined(s) {
					r.known[s] = true
				}
			}
		}
		if parts := xParts(a.key); len(parts) > 1 {
			seen := map[string]bool{}
			for _, p := range parts {
				s := a.key[p.from:p.to]
				if !seen[s] && strings.Contains(s, " ") && !joined(s) {
					seen[s] = true
					xNames[s]++
				}
			}
		}
	}
	for s, n := range xNames {
		if n >= 2 {
			r.known[s] = true
		}
	}
	for m, l := range r.byMBID {
		slices.SortFunc(l, func(a, b *creditArtist) int {
			return cmp.Or(
				falseFirst(!r.named[creditName{m, a.key}], !r.named[creditName{m, b.key}]),
				falseFirst(joined(a.key), joined(b.key)),
				cmp.Compare(a.id, b.id))
		})
	}
	for n := range r.named {
		a := r.byKey[n.key]
		if a == nil || len(a.ids()) > 0 || r.mbidOf[n.key] != n.mbid {
			continue
		}
		if b := r.alias[n.mbid]; b == nil || a.id < b.id {
			r.alias[n.mbid] = a
		}
	}
	return r
}

func falseFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

func main(a *creditArtist) int64 {
	if a.merged != 0 {
		return a.merged
	}
	return a.id
}

// hashID stands for an artist without a row. It is negative and fits a
// JavaScript number.
func hashID(s string) int64 {
	h := fnv.New64a()
	h.Write([]byte(s))
	return -max(1, int64(h.Sum64()&(1<<52-1)))
}

func (r *resolver) byArtistID(mbid string) int64 {
	if l := r.byMBID[mbid]; len(l) > 0 {
		return main(l[0])
	}
	if a := r.alias[mbid]; a != nil {
		return main(a)
	}
	return hashID("mb:" + mbid)
}

func (r *resolver) byName(key string) int64 {
	a := r.byKey[key]
	if a == nil {
		if m := r.mbidOf[key]; m != "" {
			return r.byArtistID(m)
		}
		return hashID("name:" + key)
	}
	if a.merged != 0 {
		return a.merged
	}
	ids := a.ids()
	if len(ids) == 0 && r.mbidOf[key] != "" {
		return r.byArtistID(r.mbidOf[key])
	}
	if len(ids) == 1 {
		return r.byArtistID(ids[0])
	}
	return a.id
}

// persons are the single artists of a row, possibly only itself.
func (r *resolver) persons(a *creditArtist) []int64 {
	var out []int64
	if ids := a.ids(); len(ids) > 0 {
		for _, m := range ids {
			out = append(out, r.byArtistID(m))
		}
		return out
	}
	if _, ok := r.mbidOf[a.key]; ok {
		return []int64{r.byName(a.key)}
	}
	sides := featParts(a.key)
	var parts []string
	for _, s := range sides {
		parts = append(parts, splitSide(s, r.known)...)
	}
	if len(parts) < 2 {
		return nil
	}
	for _, p := range parts {
		if p != "various artists" && p != "unknown artist" {
			out = append(out, r.byName(p))
		}
	}
	return out
}

// credits returns the credit_ids of the joint credits.
func credits(artists []creditArtist, names []creditName) map[int64][]int64 {
	r := newResolver(artists, names)
	out := map[int64][]int64{}
	for i := range artists {
		a := &artists[i]
		if a.merged != 0 || a.placeholder() {
			continue
		}
		var l []int64
		for _, p := range r.persons(a) {
			if o := r.byID[p]; p != a.id && !slices.Contains(l, p) && (o == nil || !o.placeholder()) {
				l = append(l, p)
			}
		}
		if len(l) > 0 {
			out[a.id] = l
		}
	}
	return out
}

// saveCredits brings artists.credit_ids up to date.
func saveCredits(ctx context.Context, tx pgx.Tx) error {
	var artists []creditArtist
	old := map[int64][]int64{}
	rows, err := tx.Query(ctx, `
		SELECT id, name, name_key, coalesce(mbid::text, ''), tag_mbids::text[], coalesce(merged_into, 0), credit_ids
		  FROM artists ORDER BY id`)
	if err != nil {
		return err
	}
	var a creditArtist
	var have []int64
	if _, err := pgx.ForEachRow(rows, []any{&a.id, &a.name, &a.key, &a.mbid, &a.tagMBIDs, &a.merged, &have}, func() error {
		artists = append(artists, a)
		if have != nil {
			old[a.id] = slices.Clone(have)
		}
		a, have = creditArtist{}, nil
		return nil
	}); err != nil {
		return err
	}
	var names []creditName
	var n creditName
	rows, err = tx.Query(ctx, `SELECT mbid::text, name_key FROM artist_names`)
	if err != nil {
		return err
	}
	if _, err := pgx.ForEachRow(rows, []any{&n.mbid, &n.key}, func() error {
		names = append(names, n)
		return nil
	}); err != nil {
		return err
	}

	want := credits(artists, names)
	var ids []int64
	var lists []*string
	for _, a := range artists {
		l := want[a.id]
		if slices.Equal(l, old[a.id]) {
			continue
		}
		var s *string
		if len(l) > 0 {
			str := make([]string, len(l))
			for i, x := range l {
				str[i] = strconv.FormatInt(x, 10)
			}
			v := "{" + strings.Join(str, ",") + "}"
			s = &v
		}
		ids, lists = append(ids, a.id), append(lists, s)
	}
	if len(ids) == 0 {
		return nil
	}
	_, err = tx.Exec(ctx, `
		UPDATE artists a SET credit_ids = w.ids::bigint[]
		  FROM unnest($1::bigint[], $2::text[]) AS w(id, ids)
		 WHERE a.id = w.id`, ids, lists)
	return err
}
