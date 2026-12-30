// Package artistnames keeps the names MusicBrainz knows for the artists of the
// library and makes one artist of the rows that are names of the same one: a
// band that changed its name ("Eskimo Callboy" -> "Electric Callboy") keeps
// its ID while old albums are tagged with the old name.
package artistnames

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

// Kinds of names.
const (
	KindCurrent = "current"
	KindFormer  = "former"
	KindAlias   = "alias"
)

// rank orders the kinds when one folded name has several.
var rank = map[string]int{KindCurrent: 3, KindFormer: 2, KindAlias: 1}

type name struct{ name, key, kind string }

// classify lists the names of a MusicBrainz artist, one per folded name. An
// ended "artist name" is a former name; legal names, spellings in other
// scripts and the like are only aliases.
func classify(a musicbrainz.Artist) []name {
	var out []name
	at := map[string]int{}
	add := func(n, kind string) {
		key := textnorm.Fold(n)
		if key == "" {
			return
		}
		if i, ok := at[key]; ok {
			if rank[kind] > rank[out[i].kind] {
				out[i] = name{n, key, kind}
			}
			return
		}
		at[key] = len(out)
		out = append(out, name{n, key, kind})
	}
	add(a.Name, KindCurrent)
	for _, al := range a.Aliases {
		kind := KindAlias
		if (al.Type == "" || al.Type == "Artist name") && (al.Ended || al.End != "") {
			kind = KindFormer
		}
		add(al.Name, kind)
	}
	return out
}

// Save replaces the names of an ID with those of a, and marks it as looked up.
func Save(ctx context.Context, pool *pgxpool.Pool, mbid string, a musicbrainz.Artist) error {
	var names, keys, kinds []string
	if textnorm.Fold(a.Name) != "" { // without a name the answer says nothing
		for _, n := range classify(a) {
			names, keys, kinds = append(names, n.name), append(keys, n.key), append(kinds, n.kind)
		}
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if err := markChecked(ctx, tx, mbid); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM artist_names WHERE mbid = $1::uuid`, mbid); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO artist_names (mbid, name, name_key, kind)
			SELECT $1::uuid, n.name, n.key, n.kind FROM unnest($2::text[], $3::text[], $4::text[]) AS n(name, key, kind)`,
			mbid, names, keys, kinds)
		return err
	})
}

// MarkChecked records that an ID was looked up, for one MusicBrainz doesn't
// know.
func MarkChecked(ctx context.Context, pool *pgxpool.Pool, mbid string) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return markChecked(ctx, tx, mbid) })
}

// markChecked also locks the row of the ID, so two Saves of it can't mix.
func markChecked(ctx context.Context, tx pgx.Tx, mbid string) error {
	_, err := tx.Exec(ctx, `INSERT INTO artist_names_checked (mbid) VALUES ($1::uuid)
		ON CONFLICT (mbid) DO UPDATE SET checked_at = now()`, mbid)
	return err
}
