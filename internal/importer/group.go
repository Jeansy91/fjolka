package importer

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/textnorm"
)

// Group is an album-like set of audio files found below a downloads folder.
type Group struct {
	// Root is the downloads folder, Dir the folder of the group (the root
	// itself for loose files).
	Root, Dir string
	// Key tells the albums of one folder apart; "" when the folder is one group.
	Key string
	// Files are absolute paths in natural order.
	Files []string
	// Artist, Album and Year come from the tags, else from the folder name.
	Artist, Album string
	Year          int
	// Newest is the latest change of one of the files.
	Newest time.Time
	// Busy: unfinished files lie next to the group, or it changed just now.
	Busy bool
}

// GroupOptions say what FindGroups leaves out.
type GroupOptions struct {
	// Skip are folders that are not entered (the library, other roots).
	Skip []string
	// Now and Quiet: a group changed within Quiet before Now is busy; Quiet 0
	// switches that off.
	Now   time.Time
	Quiet time.Duration
	// BadName, if set, is told of every folder that is left out because the
	// name of an audio file in it is not valid UTF-8.
	BadName func(dir string)
}

var (
	reDiscName   = regexp.MustCompile(`(?i)^\s*(?:cd|dis[ck]|dvd)[\s._-]*0*[1-9]\d?(?:\s*[-–—_.:(\[].*|\s+\S.*)?$`)
	reDiscSuffix = regexp.MustCompile(`(?i)\s*[(\[]?\s*\b(?:cd|dis[ck])\s*\d{1,2}\s*[)\]]?\s*$`)
	reNameYear   = regexp.MustCompile(`\b(19\d\d|20\d\d)\b`)
	reBrackets   = regexp.MustCompile(`\s*[(\[{][^)\]}]*[)\]}]`)
	// reOtherTake marks a bracket that names another recording; it is part of
	// the album's name.
	reOtherTake = regexp.MustCompile(`(?i)\b(live|acoustic|unplugged|remix(es|ed)?|instrumental|demo|karaoke)\b`)
	// reFormatFolder is a folder that only says format, quality or disc.
	reFormatFolder = regexp.MustCompile(`(?i)^(?:[\s._+,()\[\]-]*(?:flac|mp3|m4a|aac|alac|ogg|wav|webflac|web|lossless|cdda|cdrip|cd\d*|(?:disc|disk|dvd)[\s._-]*\d+|vbr|v0|128|192|256|320|\d+[\s-]?bits?|\d+(?:\.\d)?[\s-]?khz|\d+[\s-]?kbps))+[\s._+,()\[\]-]*$`)
)

// unfinishedExts are the endings clients give files that are not complete.
var unfinishedExts = map[string]bool{".!qb": true, ".part": true, ".aria2": true, ".crdownload": true, ".!ut": true, ".tmp": true}

// sideExts are the files that come with an album.
var sideExts = map[string]bool{
	".nfo": true, ".sfv": true, ".m3u": true, ".m3u8": true, ".cue": true, ".log": true, ".txt": true, ".url": true,
	".md5": true, ".accurip": true, ".ffp": true, ".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true,
	".bmp": true, ".tif": true, ".tiff": true, ".pdf": true, ".db": true, ".ini": true, ".lrc": true,
}

// otherAudioExts are music formats the importer doesn't take over. Their side
// files belong to them, not to an album next to them.
var otherAudioExts = map[string]bool{
	".ape": true, ".wma": true, ".dsf": true, ".dff": true, ".aif": true, ".aiff": true, ".alac": true, ".m4b": true,
	".m4p": true, ".mka": true, ".mpc": true, ".tta": true, ".tak": true, ".shn": true, ".dts": true, ".ac3": true,
}

// incompleteDir reports whether a folder holds work in progress of a client.
func incompleteDir(name string) bool {
	n := strings.ToLower(name)
	return n == "incomplete" || strings.HasPrefix(n, "_unpack_")
}

// skippedFolder reports whether dir is one of the folders, also under another name
// (a bind mount).
func skippedFolder(dir string, skip []string) bool {
	var fi os.FileInfo
	for _, s := range skip {
		if s == "" {
			continue
		}
		if Under(s, dir) {
			return true
		}
		other, err := os.Stat(s)
		if err != nil {
			continue
		}
		if fi == nil {
			if fi, err = os.Lstat(dir); err != nil {
				return false
			}
		}
		if os.SameFile(fi, other) {
			return true
		}
	}
	return false
}

type groupFile struct {
	path, artist, albumArtist, album string
	year                             int
	mtime                            time.Time
}

type folderFiles struct {
	audio []groupFile
	// unfinished are the unfinished files, without their ending, in lower case.
	unfinished []string
	// odd: an audio file whose name is not valid UTF-8 (it can't be stored).
	odd bool
}

// FindGroups walks a downloads folder and groups its audio files. Hidden
// names, side folders (Sample, Scans ...), incomplete downloads, links and the
// folders in o.Skip are left alone. Nothing is changed.
func FindGroups(ctx context.Context, root string, o GroupOptions) ([]Group, error) {
	root = filepath.Clean(root)
	if skippedFolder(root, o.Skip) {
		return nil, nil
	}
	var out []Group
	var walk func(dir string) error
	// read lists dir: its own audio goes to f, other folders are walked.
	var read func(dir string, f *folderFiles) error
	read = func(dir string, f *folderFiles) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			if dir == root {
				return err
			}
			return nil // something unreadable inside is skipped
		}
		for _, e := range entries {
			name := e.Name()
			p := filepath.Join(dir, name)
			if ext := filepath.Ext(name); !e.IsDir() && unfinishedExts[strings.ToLower(ext)] {
				f.unfinished = append(f.unfinished, strings.ToLower(strings.TrimSuffix(name, ext)))
				continue
			}
			if strings.HasPrefix(name, ".") {
				continue
			}
			if e.IsDir() {
				if skipDir(name) || incompleteDir(name) || skippedFolder(p, o.Skip) {
					continue
				}
				if dir != root && reDiscName.MatchString(name) {
					err = read(p, f)
				} else {
					err = walk(p)
				}
				if err != nil {
					return err
				}
				continue
			}
			if !e.Type().IsRegular() || !IsAudio(name) {
				continue
			}
			if !utf8.ValidString(p) {
				f.odd = true
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			f.audio = append(f.audio, readGroupFile(p, info.ModTime()))
		}
		return nil
	}
	walk = func(dir string) error {
		var f folderFiles
		if err := read(dir, &f); err != nil {
			return err
		}
		if f.odd && o.BadName != nil {
			o.BadName(dir)
		}
		if f.odd || len(f.audio) == 0 {
			return nil
		}
		sort.Slice(f.audio, func(i, j int) bool { return naturalLess(f.audio[i].path, f.audio[j].path) })
		for key, files := range splitFolder(f.audio, dir == root) {
			g := makeGroup(root, dir, key, files)
			unfinished := len(f.unfinished) > 0
			if dir == root { // loose files have nothing to do with each other
				unfinished = slices.ContainsFunc(files, func(x groupFile) bool { return beingWritten(x.path, f.unfinished) })
			}
			g.Busy = unfinished || (o.Quiet > 0 && o.Now.Sub(g.Newest) < o.Quiet)
			out = append(out, g)
		}
		return nil
	}
	if err := walk(root); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir < out[j].Dir
		}
		return out[i].Key < out[j].Key
	})
	return out, nil
}

// beingWritten reports whether an unfinished file extends the name of the file
// ("song.mp3.part") or shares its stem ("song.part", "song.flac.part").
func beingWritten(path string, unfinished []string) bool {
	stem := func(s string) string { return strings.TrimSuffix(s, filepath.Ext(s)) }
	name := strings.ToLower(filepath.Base(path))
	return slices.ContainsFunc(unfinished, func(u string) bool {
		return u == name || u == stem(name) || stem(u) == stem(name)
	})
}

func readGroupFile(p string, mtime time.Time) groupFile {
	g := groupFile{path: p, mtime: mtime}
	tags, err := taglib.ReadTags(p)
	if err != nil {
		return g
	}
	first := func(k string) string {
		for _, v := range tags[k] {
			if v = strings.TrimSpace(v); v != "" {
				return v
			}
		}
		return ""
	}
	g.artist, g.albumArtist, g.album = first(taglib.Artist), first(taglib.AlbumArtist), first(taglib.Album)
	g.year = YearOf(first(taglib.Date))
	return g
}

func albumKey(album string) string {
	if s := reDiscSuffix.ReplaceAllString(album, ""); strings.TrimSpace(s) != "" {
		album = s
	}
	return textnorm.Fold(album)
}

// splitFolder makes the groups of the audio files of one folder. Loose files
// in a root are grouped by artist and album; a file without album stands for
// itself. Elsewhere a folder is one group, unless it holds several albums and
// doesn't look like a mix.
func splitFolder(files []groupFile, loose bool) map[string][]groupFile {
	out := map[string][]groupFile{}
	if loose {
		for _, f := range files {
			key := "f\x1f" + filepath.Base(f.path)
			if a := albumKey(f.album); a != "" {
				artist := f.albumArtist
				if artist == "" {
					artist = f.artist
				}
				key = "l\x1f" + textnorm.Fold(artist) + "\x1f" + a
			}
			out[key] = append(out[key], f)
		}
		return out
	}
	albums := map[string]bool{}
	for _, f := range files {
		if a := albumKey(f.album); a != "" {
			albums[a] = true
		}
	}
	if len(albums) <= 1 || (len(files) >= 5 && len(albums)*2 > len(files)) {
		out[""] = files
		return out
	}
	for _, f := range files {
		key := "n"
		if a := albumKey(f.album); a != "" {
			key = "a\x1f" + a
		}
		out[key] = append(out[key], f)
	}
	return out
}

// common is the value most files have, "" if none has one; share is how many.
func common(files []groupFile, value func(groupFile) string) (best string, share int) {
	n := map[string]int{}
	for _, f := range files {
		if v := value(f); v != "" {
			n[v]++
			if n[v] > share || (n[v] == share && v < best) {
				best, share = v, n[v]
			}
		}
	}
	return best, share
}

func makeGroup(root, dir, key string, files []groupFile) Group {
	g := Group{Root: root, Dir: dir, Key: key}
	for _, f := range files {
		g.Files = append(g.Files, f.path)
		if f.mtime.After(g.Newest) {
			g.Newest = f.mtime
		}
		if g.Year == 0 {
			g.Year = f.year
		}
	}
	g.Album, _ = common(files, func(f groupFile) string { return f.album })
	if s := reDiscSuffix.ReplaceAllString(g.Album, ""); strings.TrimSpace(s) != "" {
		g.Album = s
	}
	g.Artist, _ = common(files, func(f groupFile) string { return f.albumArtist })
	if g.Artist == "" {
		var n int
		g.Artist, n = common(files, func(f groupFile) string { return f.artist })
		if n > 0 && n*2 <= len(files) {
			g.Artist = "Various Artists"
		}
	}
	artist, album, year := g.FolderNames()
	if g.Artist == "" {
		g.Artist = artist
	}
	if g.Album == "" {
		g.Album = album
	}
	if g.Year == 0 {
		g.Year = year
	}
	return g
}

// FolderNames is what the name of the group's folder says. Loose files have no
// folder name.
func (g Group) FolderNames() (artist, album string, year int) {
	if g.Dir == g.Root {
		return "", "", 0
	}
	// "Album/FLAC" is named by the folder above.
	dir := g.Dir
	for reFormatFolder.MatchString(filepath.Base(dir)) {
		p := filepath.Dir(dir)
		if p == g.Root || !Under(g.Root, p) {
			break
		}
		dir = p
	}
	parent := ""
	if p := filepath.Dir(dir); p != g.Root && Under(g.Root, p) {
		parent = filepath.Base(p)
	}
	return ParseFolderName(filepath.Base(dir), parent)
}

// sceneParts splits a scene name with spaces, "Artist-Album Name-16BIT-WEB-
// FLAC-2021-GRP", at the hyphens outside brackets. It is nil unless a part
// after the album is technical or a year.
func sceneParts(name string) []string {
	var parts []string
	depth, from := 0, 0
	for i, r := range name {
		switch r {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case '-':
			if depth <= 0 {
				parts = append(parts, strings.TrimSpace(name[from:i]))
				from = i + 1
			}
		}
	}
	parts = append(parts, strings.TrimSpace(name[from:]))
	if len(parts) < 3 || parts[0] == "" || parts[1] == "" {
		return nil
	}
	for _, p := range parts[2:] {
		ws := splitWords(p)
		if len(ws) == 0 {
			continue
		}
		if k := ws[0].key; technical(ws, 0) || (len(ws) == 1 && (reYearWord.MatchString(k) || k == "web" || k == "cd" || k == "2cd" || k == "vinyl")) {
			return parts
		}
	}
	return nil
}

// ParseFolderName reads artist, album and year from a folder name: "Artist -
// Album (2003) [FLAC]", the scene form "Artist-Album-2003-GRP" (also with
// spaces in the names), or an album folder below a folder of the artist
// (parent).
func ParseFolderName(name, parent string) (artist, album string, year int) {
	scene := !strings.Contains(name, " ")
	name = strings.ReplaceAll(name, "_", " ")
	if y := reNameYear.FindAllString(name, -1); len(y) > 0 {
		year = atoi(y[len(y)-1])
	}
	clean := strings.TrimSpace(reBrackets.ReplaceAllStringFunc(name, func(b string) string {
		if reOtherTake.MatchString(b) {
			return b
		}
		return ""
	}))
	if clean == "" {
		clean = strings.TrimSpace(name)
	}
	parts := strings.Split(clean, " - ")
	if len(parts) >= 2 {
		artist = strings.TrimSpace(parts[0])
		rest := parts[1:]
		for len(rest) > 1 && reNameYear.FindString(rest[0]) == strings.TrimSpace(rest[0]) {
			rest = rest[1:]
		}
		return artist, strings.TrimSpace(rest[0]), year
	}
	if p := strings.Split(clean, "-"); scene && len(p) >= 3 && year > 0 {
		return strings.TrimSpace(p[0]), strings.TrimSpace(p[1]), year
	}
	// With spaces the album keeps its brackets: "(Acoustic)" belongs to it.
	if p := sceneParts(name); !scene && p != nil {
		return p[0], p[1], year
	}
	return strings.TrimSpace(strings.ReplaceAll(parent, "_", " ")), clean, year
}

// SideOptions limit what SideFiles takes.
type SideOptions struct {
	// Skip are folders that are not entered.
	Skip []string
	// Shared: the group's folder is one many downloads share, so only lyrics
	// next to the audio belong to the group.
	Shared bool
}

// SideFiles lists the files that belong to a group besides its audio: the
// lyrics next to it, and, when the group has its folder to itself, covers,
// logs, cue sheets and the like below it. A folder below it that holds
// anything else (a film, software) is left alone, and so are files named like
// such a file.
func SideFiles(g Group, o SideOptions) []string {
	own := map[string]bool{}
	for _, f := range g.Files {
		own[f] = true
	}
	found := map[string]bool{}
	for _, f := range g.Files {
		stem := strings.TrimSuffix(f, filepath.Ext(f))
		shared := false
		for ext := range audioExts {
			for _, other := range []string{stem + ext, stem + strings.ToUpper(ext)} {
				if fi, err := os.Lstat(other); err == nil && fi.Mode().IsRegular() && !own[other] && !sameEntry(other, own) {
					shared = true
				}
			}
		}
		if shared {
			continue
		}
		for _, e := range []string{".lrc", ".LRC"} {
			if fi, err := os.Lstat(stem + e); err == nil && fi.Mode().IsRegular() {
				found[stem+e] = true
				break
			}
		}
	}
	if g.Dir != g.Root && !o.Shared && !otherAudio(g.Dir, own) {
		sideTree(g.Dir, o.Skip, true, found)
	}
	out := make([]string, 0, len(found))
	for f := range found {
		if utf8.ValidString(f) {
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return out
}

// sameEntry reports whether p is one of the files under another spelling
// (a case insensitive file system).
func sameEntry(p string, files map[string]bool) bool {
	for f := range files {
		if strings.EqualFold(f, p) {
			return true
		}
	}
	return false
}

// otherAudio reports whether the tree holds music that is not one of own.
func otherAudio(dir string, own map[string]bool) bool {
	found := false
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			found = true // what can't be read may be music
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			n := strings.ToLower(name)
			if p != dir && (n == "sample" || n == "samples" || strings.HasPrefix(name, ".")) {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || own[p] {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		if audioExts[ext] || otherAudioExts[ext] {
			found = true
		}
		return nil
	})
	return found
}

func sideTree(dir string, skip []string, top bool, found map[string]bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var foreign []string
	for _, e := range entries {
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if !e.IsDir() && !strings.HasPrefix(e.Name(), ".") && !sideExts[ext] && !audioExts[ext] {
			foreign = append(foreign, strings.ToLower(strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))))
		}
	}
	if !top && len(foreign) > 0 {
		return
	}
	for _, e := range entries {
		name := e.Name()
		p := filepath.Join(dir, name)
		if strings.HasPrefix(name, ".") {
			continue
		}
		if e.IsDir() {
			if !incompleteDir(name) && !skippedFolder(p, skip) {
				sideTree(p, skip, false, found)
			}
			continue
		}
		if !e.Type().IsRegular() || !sideExts[strings.ToLower(filepath.Ext(name))] {
			continue
		}
		stem := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
		if !slices.ContainsFunc(foreign, func(f string) bool {
			return stem == f || strings.HasPrefix(stem, f+"-") || strings.HasPrefix(stem, f+".")
		}) {
			found[p] = true
		}
	}
}

// ScanFiles is Scan for a fixed list of files below base. A file that is
// gone or unreadable is listed as unreadable. The cover is taken from the
// folders of the files only when no other music is below base.
func ScanFiles(base string, files []string) (Source, error) {
	var src Source
	base = filepath.Clean(base)
	own := map[string]bool{}
	dirs := map[string]bool{base: true}
	list := slices.Clone(files)
	sort.Slice(list, func(i, j int) bool { return naturalLess(list[i], list[j]) })
	for _, p := range list {
		p = filepath.Clean(p)
		if p == base || !Under(base, p) {
			return src, ErrNotFound
		}
		own[p] = true
		f, err := readFile(base, p)
		if err != nil {
			src.Unreadable = append(src.Unreadable, filepath.ToSlash(relTo(base, p)))
			continue
		}
		dirs[filepath.Dir(p)] = true
		src.Files = append(src.Files, f)
	}
	if len(src.Files) == 0 && !slices.ContainsFunc(list, func(p string) bool { _, err := os.Lstat(p); return err == nil }) {
		return src, ErrNotFound
	}
	if otherAudio(base, own) {
		return src, nil
	}
	var covers []string
	for dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") || (ext != ".jpg" && ext != ".jpeg" && ext != ".png") {
				continue
			}
			if info, err := e.Info(); err == nil && info.Size() <= maxImageBytes {
				covers = append(covers, filepath.Join(dir, e.Name()))
			}
		}
	}
	slices.Sort(covers)
	src.Cover = pickCover(base, covers)
	return src, nil
}
