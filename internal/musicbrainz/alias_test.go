package musicbrainz

import (
	"encoding/json"
	"testing"
)

// Lookups and searches name the dates of an alias differently.
func TestAliasDates(t *testing.T) {
	for shape, body := range map[string]string{
		"lookup": `{"name":"Electric Callboy","aliases":[{"name":"Eskimo Callboy","type":"Artist name","begin":null,"end":"2022-03-09","ended":true}]}`,
		"search": `{"name":"Electric Callboy","aliases":[{"name":"Eskimo Callboy","type":"Artist name","begin-date":null,"end-date":"2022-03-09"}]}`,
	} {
		var a Artist
		if err := json.Unmarshal([]byte(body), &a); err != nil {
			t.Fatal(err)
		}
		got := a.Aliases[0]
		if got.Name != "Eskimo Callboy" || got.Type != "Artist name" || got.Begin != "" || got.End != "2022-03-09" || got.Ended != (shape == "lookup") {
			t.Errorf("%s: %+v", shape, got)
		}
	}
}
