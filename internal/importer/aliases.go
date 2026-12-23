package importer

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.senan.xyz/taglib"
)

// tagAlias is a standard tag and the other spellings taggers use for it.
type tagAlias struct {
	std string
	// also are tags that count as the standard one being there.
	also  []string
	names []string
}

// The totals come before the disc number, so a written total wins over the one
// of a "2/3" disc value.
var tagAliases = []tagAlias{
	{std: "ORIGINALYEAR", names: []string{"ORIGYEAR", "ORIG YEAR", "ORIG_YEAR", "ORIGINAL YEAR", "ORIGINAL_YEAR"}},
	{std: taglib.OriginalDate, names: []string{"ORIGDATE", "ORIGINAL DATE", "ORIGINAL_DATE", "ORIGINALRELEASEDATE", "ORIGINAL RELEASE DATE"}},
	{std: "DISCTOTAL", also: []string{"TOTALDISCS"}, names: []string{"TOTALDISKS", "DISKTOTAL"}},
	{std: taglib.DiscNumber, names: []string{"DISC", "DISK", "DISKNUMBER", "DISC NUMBER", "DISK NUMBER"}},
}

var (
	reDate = regexp.MustCompile(`^(\d{4})(-(0[1-9]|1[0-2])(-(0[1-9]|[12]\d|3[01]))?)?`)
	reYear = regexp.MustCompile(`\b(1[89]\d\d|20\d\d)\b`)
	reDisc = regexp.MustCompile(`^\s*0*([1-9]\d{0,2})\s*(?:/\s*0*([1-9]\d{0,2})\s*)?$`)
)

// NormalizeDate returns "1997", "1997-05" or "1997-05-21" from a date as tags
// write it, or "" when it holds no year.
func NormalizeDate(v string) string {
	v = strings.TrimSpace(v)
	if m := reDate.FindString(v); m != "" && !strings.HasPrefix(m, "0000") {
		rest := v[len(m):]
		if rest == "" || rest[0] < '0' || rest[0] > '9' {
			return m
		}
	}
	return reYear.FindString(v)
}

// YearOf is the year of a date of NormalizeDate, 0 when there is none.
func YearOf(date string) int {
	if len(date) < 4 {
		return 0
	}
	y, err := strconv.Atoi(date[:4])
	if err != nil {
		return 0
	}
	return y
}

func hasValue(tags map[string][]string, key string) bool {
	return slices.ContainsFunc(tags[key], func(v string) bool { return strings.TrimSpace(v) != "" })
}

// carryAliases works out what becomes of other spellings in tags (keys in upper
// case): add are the standard tags that are missing and get a value from an
// alias, drop the aliases that go because the standard tag is there or added.
// An alias whose value says nothing (no year, no disc number) and has no
// standard tag beside it is left alone.
func carryAliases(tags map[string][]string) (add map[string]string, drop []string) {
	add = map[string]string{}
	there := func(a tagAlias) bool {
		_, added := add[a.std]
		return added || hasValue(tags, a.std) || slices.ContainsFunc(a.also, func(k string) bool { return hasValue(tags, k) })
	}
	for _, a := range tagAliases {
		for _, name := range a.names {
			if there(a) {
				break
			}
			for _, v := range tags[name] {
				if val, total := aliasValue(a.std, v); val != "" {
					add[a.std] = val
					if total != "" && !hasValue(tags, "DISCTOTAL") && !hasValue(tags, "TOTALDISCS") && add["DISCTOTAL"] == "" {
						add["DISCTOTAL"] = total
					}
					break
				}
			}
		}
		if !there(a) {
			continue
		}
		for _, name := range a.names {
			if _, ok := tags[name]; ok {
				drop = append(drop, name)
			}
		}
	}
	return add, drop
}

// aliasValue turns the value of an alias into one of the standard tag; total is
// the number of discs of a "2/3" value.
func aliasValue(std, v string) (val, total string) {
	switch std {
	case "ORIGINALYEAR":
		return reYear.FindString(v), ""
	case taglib.OriginalDate:
		return NormalizeDate(v), ""
	}
	m := reDisc.FindStringSubmatch(v)
	if m == nil {
		return "", ""
	}
	if std == taglib.DiscNumber {
		return m[1], m[2]
	}
	return m[1], ""
}

func upperKeys(tags map[string][]string) map[string][]string {
	out := make(map[string][]string, len(tags))
	for k, v := range tags {
		out[strings.ToUpper(k)] = v
	}
	return out
}

func firstDate(tags map[string][]string, key string) string {
	for _, v := range tags[key] {
		if d := NormalizeDate(v); d != "" {
			return d
		}
	}
	return ""
}

// OriginalDateOf is the first release date the tags of a file tell
// (ORIGINALDATE, else ORIGINALYEAR, in any spelling), or "".
func OriginalDateOf(tags map[string][]string) string {
	have := upperKeys(tags)
	add, _ := carryAliases(have)
	for k, v := range add {
		have[k] = []string{v}
	}
	if d := firstDate(have, taglib.OriginalDate); d != "" {
		return d
	}
	return firstDate(have, "ORIGINALYEAR")
}

// PlanFill plans adding what a file lacks and is known: aliases whose standard
// tag is missing move there, and ORIGINALDATE and ORIGINALYEAR are filled from
// each other or from originalDate, the first release date of the album ("" when
// unknown). Nothing that is there is overwritten. Changed lists the added tags,
// Removed the carried over aliases.
func PlanFill(existing map[string][]string, originalDate string) TagChange {
	have := upperKeys(existing)
	c := TagChange{Result: map[string][]string{}}
	for k, v := range have {
		c.Result[k] = dedupe(v)
	}
	add, drop := carryAliases(have)
	set := func(k, v string) {
		c.Result[k] = []string{v}
		c.Changed = append(c.Changed, k)
	}
	for k, v := range add {
		set(k, v)
	}
	for _, a := range tagAliases {
		if _, ok := add[a.std]; !ok {
			continue
		}
		for _, name := range a.names {
			// Only an alias that goes into an added tag goes.
			if slices.Contains(drop, name) {
				delete(c.Result, name)
				c.Removed = append(c.Removed, name)
			}
		}
	}
	album := NormalizeDate(originalDate)
	year := firstDate(c.Result, "ORIGINALYEAR")
	if !hasValue(c.Result, taglib.OriginalDate) {
		// The album's date is more precise, but must not contradict the file's year.
		switch {
		case album != "" && (year == "" || YearOf(year) == YearOf(album)):
			set(taglib.OriginalDate, album)
		case year != "":
			set(taglib.OriginalDate, year)
		}
	}
	if !hasValue(c.Result, "ORIGINALYEAR") {
		d := firstDate(c.Result, taglib.OriginalDate)
		if d == "" {
			d = album
		}
		if d != "" {
			set("ORIGINALYEAR", d[:4])
		}
	}
	slices.Sort(c.Changed)
	slices.Sort(c.Removed)
	return c
}
