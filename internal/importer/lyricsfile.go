package importer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeansy91/fjolka/internal/lyrics"
)

// LyricsPath is the .lrc file that belongs to an audio file.
func LyricsPath(audio string) string {
	return strings.TrimSuffix(audio, filepath.Ext(audio)) + ".lrc"
}

// HasLyricsFile reports whether a lyrics file (.lrc or .LRC) is next to the audio file.
func HasLyricsFile(audio string) bool {
	stem := strings.TrimSuffix(audio, filepath.Ext(audio))
	for _, e := range []string{".lrc", ".LRC"} {
		if _, err := os.Lstat(stem + e); err == nil {
			return true
		}
	}
	return false
}

// ExtractLyrics saves lyrics embedded in tags as a .lrc file next to the
// audio file dstAudio, so that removing them from the tags loses nothing.
// Nothing happens when a lyrics file is there already or the tags hold none.
// It returns the file it created, "" if none. The file is written under a
// temporary name and never replaces anything.
func ExtractLyrics(tags map[string][]string, dstAudio string, id int64) (string, error) {
	if HasLyricsFile(dstAudio) {
		return "", nil
	}
	text, ok := lyrics.EmbeddedLRC(tags)
	if !ok || len(text) > MaxLyricsBytes {
		return "", nil
	}
	dst := LyricsPath(dstAudio)
	tmp := filepath.Join(filepath.Dir(dst), fmt.Sprintf(".fjolka-%d-%s", id, filepath.Base(dst)))
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil { //nolint:gosec // library files must stay readable by players, Samba and the scanner
		_ = os.Remove(tmp)
		return "", err
	}
	if err := moveInto(tmp, dst, false); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return dst, nil
}
