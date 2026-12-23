package artistfiles

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// nfoName is the file Jellyfin and Kodi keep artist information in.
const nfoName = "artist.nfo"

var (
	// primaryStems are the names of an artist picture, in Jellyfin's lookup order.
	primaryStems = []string{"folder", "poster", "cover", "jacket", "default", "albumart"}
	// backdropStems are the names of a background picture, in lookup order.
	backdropStems = []string{"fanart", "backdrop"}
	// otherStems are further artwork Jellyfin and Kodi keep next to an artist.
	otherStems = []string{"logo", "clearlogo", "banner", "thumb", "landscape"}
	imageExts  = []string{".jpg", ".jpeg", ".png", ".webp"}
)

// IsNFO reports whether name is an artist NFO.
func IsNFO(name string) bool { return strings.EqualFold(name, nfoName) }

// IsArtistFile reports whether name is a file that belongs to an artist folder:
// the NFO or one of the artist images.
func IsArtistFile(name string) bool {
	if IsNFO(name) {
		return true
	}
	stem, ext := splitName(name)
	return slices.Contains(imageExts, ext) &&
		(slices.Contains(primaryStems, stem) || slices.Contains(backdropStems, stem) || slices.Contains(otherStems, stem))
}

// splitName returns the lower case stem and extension of a file name.
func splitName(name string) (stem, ext string) {
	ext = filepath.Ext(name)
	return strings.ToLower(strings.TrimSuffix(name, ext)), strings.ToLower(ext)
}

var discFolder = regexp.MustCompile(`(?i)^(cd|disc|disk|dvd)[ _.-]*\d{1,2}\b`)

// IsDiscFolder reports whether a folder name is a disc of an album, like "CD1"
// or "Disc 2".
func IsDiscFolder(name string) bool { return discFolder.MatchString(name) }
