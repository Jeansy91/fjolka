package artistfiles

import (
	"path"
	"sort"
	"strings"

	"github.com/jeansy91/fjolka/internal/textnorm"
)

// folderIndex finds the artist folders. It is fed every track of the library
// once; paths are relative to the library root, with "/".
type folderIndex struct {
	// names holds the folder names each album artist may have, folded.
	names map[int64]map[string]bool
	// others are the names of artist rows merged into one.
	others map[int64]map[string]bool
	dirs   map[string]*dirInfo
	// albumDirs are the folders the albums of an artist lie in.
	albumDirs map[int64]map[string]bool
}

// dirInfo describes a folder with all audio files below it.
type dirInfo struct {
	owner  int64 // the only album artist; 0 when there are several
	tracks int
	album  int64 // the first album seen
	albums bool  // more than one album
}

func newFolderIndex() *folderIndex {
	return &folderIndex{names: map[int64]map[string]bool{}, others: map[int64]map[string]bool{}, dirs: map[string]*dirInfo{}, albumDirs: map[int64]map[string]bool{}}
}

// folderKey is a folder name in the form names are compared in.
func folderKey(s string) string { return strings.TrimRight(textnorm.Fold(s), " .") }

// addArtist registers an album artist that gets a folder, with the names the
// folder may have.
func (x *folderIndex) addArtist(id int64, names []string) { x.names[id] = folderKeys(names) }

// addOtherNames registers names a folder of the artist may have if none
// carries one of the names of addArtist.
func (x *folderIndex) addOtherNames(id int64, names []string) { x.others[id] = folderKeys(names) }

func folderKeys(names []string) map[string]bool {
	set := map[string]bool{}
	for _, n := range names {
		if k := folderKey(n); k != "" {
			set[k] = true
		}
	}
	return set
}

// addTrack adds a track of an album. Artists that were not registered count
// too: their tracks make a folder shared.
func (x *folderIndex) addTrack(artistID, albumID int64, rel string) {
	dir := path.Dir(rel)
	for d := dir; d != "." && d != "/"; d = path.Dir(d) {
		in := x.dirs[d]
		if in == nil {
			in = &dirInfo{owner: artistID, album: albumID}
			x.dirs[d] = in
		}
		if in.owner != artistID {
			in.owner = 0
		}
		if in.album != albumID {
			in.albums = true
		}
		in.tracks++
	}
	if _, ok := x.names[artistID]; !ok || dir == "." {
		return
	}
	album := dir
	if IsDiscFolder(path.Base(album)) {
		album = path.Dir(album)
	}
	if x.albumDirs[artistID] == nil {
		x.albumDirs[artistID] = map[string]bool{}
	}
	x.albumDirs[artistID][album] = true
}

// folderNamed returns the folder on the way to the artist's tracks that has
// one of names and the most tracks, or "".
func (x *folderIndex) folderNamed(id int64, names map[string]bool) string {
	best, bestN := "", 0
	count := map[string]int{}
	for album := range x.albumDirs[id] {
		for d := album; d != "." && d != "/"; d = path.Dir(d) {
			if names[folderKey(path.Base(d))] && !IsDiscFolder(path.Base(d)) {
				// Tracks of others below don't count.
				count[d] = x.dirs[d].tracks
			}
		}
	}
	for d, n := range count {
		if n > bestN || (n == bestN && shorterPath(d, best)) {
			best, bestN = d, n
		}
	}
	return best
}

// folders returns the artist folder of each artist that has one. A folder
// named like the artist wins, then one named like a merged name; else it is the common parent of the album
// folders, if it holds nothing but at least two albums of that artist. No two
// artists get the same folder.
func (x *folderIndex) folders() map[int64]string {
	// The folders on the way to an artist's tracks that carry their name.
	named := map[int64]string{}
	claims := map[string]int{}
	ids := make([]int64, 0, len(x.albumDirs))
	for id := range x.albumDirs {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		best := x.folderNamed(id, x.names[id])
		if best == "" {
			best = x.folderNamed(id, x.others[id])
		}
		if best != "" {
			named[id] = best
			claims[best]++
		}
	}
	out := map[int64]string{}
	for _, id := range ids {
		if d, ok := named[id]; ok {
			if claims[d] == 1 {
				out[id] = d
			}
			continue
		}
		parent := ""
		for album := range x.albumDirs[id] {
			p := path.Dir(album)
			if parent == "" {
				parent = p
			}
			for parent != "." && p != parent && !strings.HasPrefix(p, parent+"/") {
				parent = path.Dir(parent)
			}
		}
		if parent == "." || parent == "" || claims[parent] > 0 {
			continue
		}
		if in := x.dirs[parent]; in != nil && in.owner == id && in.albums {
			out[id] = parent
		}
	}
	return out
}

// shorterPath orders folders of equal weight: the outer one first.
func shorterPath(a, b string) bool {
	if b == "" {
		return true
	}
	if na, nb := strings.Count(a, "/"), strings.Count(b, "/"); na != nb {
		return na < nb
	}
	return a < b
}
