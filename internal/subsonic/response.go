package subsonic

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// APIVersion is the Subsonic REST API version this server implements.
const APIVersion = "1.16.1"

// Error codes defined by the Subsonic API.
const (
	CodeGeneric         = 0
	CodeMissingParam    = 10
	CodeClientUpgrade   = 20
	CodeServerUpgrade   = 30
	CodeWrongCreds      = 40
	CodeTokenUnsupp     = 41
	CodeAuthUnsupported = 42
	CodeConflictingAuth = 43
	CodeInvalidAPIKey   = 44
	CodeNotAuthorized   = 50
	CodeTrialExpired    = 60
	CodeNotFound        = 70
)

// Error is an API error. Handlers return it; the dispatcher turns it into
// the error envelope (HTTP status 200, as the specification expects).
type Error struct {
	Code    int    `xml:"code,attr" json:"code"`
	Message string `xml:"message,attr,omitempty" json:"message,omitempty"`
}

func (e *Error) Error() string { return e.Message }

func errMissing(param string) *Error {
	return &Error{CodeMissingParam, "Required parameter is missing: " + param}
}
func errNotFound(what string) *Error { return &Error{CodeNotFound, what + " not found"} }
func errGeneric(msg string) *Error   { return &Error{CodeGeneric, msg} }

// Response is the envelope of every answer. One set of structs serves XML
// (attributes and elements as in the official schema) and JSON (the same
// fields, arrays for repeated elements). Exactly one payload field is set.
type Response struct {
	XMLName       xml.Name `xml:"http://subsonic.org/restapi subsonic-response" json:"-"`
	Status        string   `xml:"status,attr" json:"status"`
	Version       string   `xml:"version,attr" json:"version"`
	Type          string   `xml:"type,attr,omitempty" json:"type,omitempty"`
	ServerVersion string   `xml:"serverVersion,attr,omitempty" json:"serverVersion,omitempty"`
	OpenSubsonic  bool     `xml:"openSubsonic,attr,omitempty" json:"openSubsonic,omitempty"`

	Error                  *Error                  `xml:"error,omitempty" json:"error,omitempty"`
	License                *License                `xml:"license,omitempty" json:"license,omitempty"`
	MusicFolders           *MusicFolders           `xml:"musicFolders,omitempty" json:"musicFolders,omitempty"`
	Indexes                *Indexes                `xml:"indexes,omitempty" json:"indexes,omitempty"`
	Directory              *Directory              `xml:"directory,omitempty" json:"directory,omitempty"`
	Genres                 *Genres                 `xml:"genres,omitempty" json:"genres,omitempty"`
	Artists                *ArtistsID3             `xml:"artists,omitempty" json:"artists,omitempty"`
	Artist                 *ArtistWithAlbums       `xml:"artist,omitempty" json:"artist,omitempty"`
	Album                  *AlbumWithSongs         `xml:"album,omitempty" json:"album,omitempty"`
	Song                   *Child                  `xml:"song,omitempty" json:"song,omitempty"`
	User                   *User                   `xml:"user,omitempty" json:"user,omitempty"`
	Users                  *Users                  `xml:"users,omitempty" json:"users,omitempty"`
	AlbumList              *AlbumList              `xml:"albumList,omitempty" json:"albumList,omitempty"`
	AlbumList2             *AlbumList2             `xml:"albumList2,omitempty" json:"albumList2,omitempty"`
	RandomSongs            *Songs                  `xml:"randomSongs,omitempty" json:"randomSongs,omitempty"`
	SongsByGenre           *Songs                  `xml:"songsByGenre,omitempty" json:"songsByGenre,omitempty"`
	SimilarSongs           *Songs                  `xml:"similarSongs,omitempty" json:"similarSongs,omitempty"`
	SimilarSongs2          *Songs                  `xml:"similarSongs2,omitempty" json:"similarSongs2,omitempty"`
	TopSongs               *Songs                  `xml:"topSongs,omitempty" json:"topSongs,omitempty"`
	InternetRadioStations  *Empty                  `xml:"internetRadioStations,omitempty" json:"internetRadioStations,omitempty"`
	Podcasts               *Empty                  `xml:"podcasts,omitempty" json:"podcasts,omitempty"`
	NewestPodcasts         *Empty                  `xml:"newestPodcasts,omitempty" json:"newestPodcasts,omitempty"`
	Shares                 *Empty                  `xml:"shares,omitempty" json:"shares,omitempty"`
	ChatMessages           *Empty                  `xml:"chatMessages,omitempty" json:"chatMessages,omitempty"`
	ArtistInfo             *ArtistInfo             `xml:"artistInfo,omitempty" json:"artistInfo,omitempty"`
	ArtistInfo2            *ArtistInfo2            `xml:"artistInfo2,omitempty" json:"artistInfo2,omitempty"`
	Lyrics                 *LyricsText             `xml:"lyrics,omitempty" json:"lyrics,omitempty"`
	LyricsList             *LyricsList             `xml:"lyricsList,omitempty" json:"lyricsList,omitempty"`
	PlayQueue              *PlayQueue              `xml:"playQueue,omitempty" json:"playQueue,omitempty"`
	PlayQueueByIndex       *PlayQueueByIndex       `xml:"playQueueByIndex,omitempty" json:"playQueueByIndex,omitempty"`
	Bookmarks              *Bookmarks              `xml:"bookmarks,omitempty" json:"bookmarks,omitempty"`
	Playlists              *Playlists              `xml:"playlists,omitempty" json:"playlists,omitempty"`
	Playlist               *PlaylistWithSongs      `xml:"playlist,omitempty" json:"playlist,omitempty"`
	NowPlaying             *NowPlaying             `xml:"nowPlaying,omitempty" json:"nowPlaying,omitempty"`
	Starred                *Starred                `xml:"starred,omitempty" json:"starred,omitempty"`
	Starred2               *Starred2               `xml:"starred2,omitempty" json:"starred2,omitempty"`
	SearchResult           *SearchResult           `xml:"searchResult,omitempty" json:"searchResult,omitempty"`
	SearchResult2          *SearchResult2          `xml:"searchResult2,omitempty" json:"searchResult2,omitempty"`
	SearchResult3          *SearchResult3          `xml:"searchResult3,omitempty" json:"searchResult3,omitempty"`
	AlbumInfo              *AlbumInfo              `xml:"albumInfo,omitempty" json:"albumInfo,omitempty"`
	OpenSubsonicExtensions []OpenSubsonicExtension `xml:"openSubsonicExtensions,omitempty" json:"openSubsonicExtensions,omitempty"`
}

// Empty is a list element without items (internet radio stations, podcasts,
// shares and chat messages, which Fjolka doesn't have).
type Empty struct{}

type License struct {
	Valid bool `xml:"valid,attr" json:"valid"`
}

type MusicFolders struct {
	MusicFolder []MusicFolder `xml:"musicFolder" json:"musicFolder,omitempty"`
}

type MusicFolder struct {
	ID   int    `xml:"id,attr" json:"id"`
	Name string `xml:"name,attr,omitempty" json:"name,omitempty"`
}

// Artist is the folder-style artist of getIndexes and directory listings.
type Artist struct {
	// ID is empty for a similar artist that is not in the library.
	ID         string `xml:"id,attr,omitempty" json:"id,omitempty"`
	Name       string `xml:"name,attr" json:"name"`
	Starred    string `xml:"starred,attr,omitempty" json:"starred,omitempty"`
	UserRating int    `xml:"userRating,attr,omitempty" json:"userRating,omitempty"`
}

type Index struct {
	Name   string   `xml:"name,attr" json:"name"`
	Artist []Artist `xml:"artist" json:"artist,omitempty"`
}

type Indexes struct {
	LastModified    int64   `xml:"lastModified,attr" json:"lastModified"`
	IgnoredArticles string  `xml:"ignoredArticles,attr" json:"ignoredArticles"`
	Index           []Index `xml:"index" json:"index,omitempty"`
}

type Directory struct {
	ID         string  `xml:"id,attr" json:"id"`
	Parent     string  `xml:"parent,attr,omitempty" json:"parent,omitempty"`
	Name       string  `xml:"name,attr" json:"name"`
	Starred    string  `xml:"starred,attr,omitempty" json:"starred,omitempty"`
	UserRating int     `xml:"userRating,attr,omitempty" json:"userRating,omitempty"`
	PlayCount  int64   `xml:"playCount,attr,omitempty" json:"playCount,omitempty"`
	Child      []Child `xml:"child" json:"child,omitempty"`
}

type Genre struct {
	SongCount  int    `xml:"songCount,attr" json:"songCount"`
	AlbumCount int    `xml:"albumCount,attr" json:"albumCount"`
	Value      string `xml:",chardata" json:"value"`
}

type Genres struct {
	Genre []Genre `xml:"genre" json:"genre,omitempty"`
}

// ArtistID3 is an artist of the tag-based (ID3) browsing endpoints.
type ArtistID3 struct {
	// ID is empty for a similar artist that is not in the library.
	ID         string `xml:"id,attr,omitempty" json:"id,omitempty"`
	Name       string `xml:"name,attr" json:"name"`
	CoverArt   string `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	AlbumCount int    `xml:"albumCount,attr" json:"albumCount"`
	Starred    string `xml:"starred,attr,omitempty" json:"starred,omitempty"`
	UserRating int    `xml:"userRating,attr,omitempty" json:"userRating,omitempty"`
	// OpenSubsonic.
	MusicBrainzID  string `xml:"musicBrainzId,attr,omitempty" json:"musicBrainzId,omitempty"`
	SortName       string `xml:"sortName,attr,omitempty" json:"sortName,omitempty"`
	ArtistImageURL string `xml:"artistImageUrl,attr,omitempty" json:"artistImageUrl,omitempty"`
}

type IndexID3 struct {
	Name   string      `xml:"name,attr" json:"name"`
	Artist []ArtistID3 `xml:"artist" json:"artist,omitempty"`
}

type ArtistsID3 struct {
	IgnoredArticles string     `xml:"ignoredArticles,attr" json:"ignoredArticles"`
	Index           []IndexID3 `xml:"index" json:"index,omitempty"`
}

type ArtistWithAlbums struct {
	ArtistID3
	Album []AlbumID3 `xml:"album" json:"album,omitempty"`
}

type ItemGenre struct {
	Name string `xml:"name,attr" json:"name"`
}

type ItemArtist struct {
	ID   string `xml:"id,attr" json:"id"`
	Name string `xml:"name,attr" json:"name"`
}

// AlbumID3 is an album of the tag-based browsing endpoints.
type AlbumID3 struct {
	ID         string `xml:"id,attr" json:"id"`
	Name       string `xml:"name,attr" json:"name"`
	Artist     string `xml:"artist,attr,omitempty" json:"artist,omitempty"`
	ArtistID   string `xml:"artistId,attr,omitempty" json:"artistId,omitempty"`
	CoverArt   string `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	SongCount  int    `xml:"songCount,attr" json:"songCount"`
	Duration   int    `xml:"duration,attr" json:"duration"`
	PlayCount  int64  `xml:"playCount,attr,omitempty" json:"playCount,omitempty"`
	Created    string `xml:"created,attr" json:"created"`
	Starred    string `xml:"starred,attr,omitempty" json:"starred,omitempty"`
	UserRating int    `xml:"userRating,attr,omitempty" json:"userRating,omitempty"`
	Year       int    `xml:"year,attr,omitempty" json:"year,omitempty"`
	Genre      string `xml:"genre,attr,omitempty" json:"genre,omitempty"`
	// OpenSubsonic.
	Played        string       `xml:"played,attr,omitempty" json:"played,omitempty"`
	MusicBrainzID string       `xml:"musicBrainzId,attr,omitempty" json:"musicBrainzId,omitempty"`
	IsCompilation bool         `xml:"isCompilation,attr" json:"isCompilation"`
	SortName      string       `xml:"sortName,attr,omitempty" json:"sortName,omitempty"`
	DisplayArtist string       `xml:"displayArtist,attr,omitempty" json:"displayArtist,omitempty"`
	Genres        []ItemGenre  `xml:"genres" json:"genres,omitempty"`
	Artists       []ItemArtist `xml:"artists" json:"artists,omitempty"`
}

type AlbumWithSongs struct {
	AlbumID3
	Song []Child `xml:"song" json:"song,omitempty"`
}

// Child is a song, or an album or artist in the folder view (isDir).
type Child struct {
	ID          string `xml:"id,attr" json:"id"`
	Parent      string `xml:"parent,attr,omitempty" json:"parent,omitempty"`
	IsDir       bool   `xml:"isDir,attr" json:"isDir"`
	Title       string `xml:"title,attr" json:"title"`
	Album       string `xml:"album,attr,omitempty" json:"album,omitempty"`
	Artist      string `xml:"artist,attr,omitempty" json:"artist,omitempty"`
	Track       int    `xml:"track,attr,omitempty" json:"track,omitempty"`
	Year        int    `xml:"year,attr,omitempty" json:"year,omitempty"`
	Genre       string `xml:"genre,attr,omitempty" json:"genre,omitempty"`
	CoverArt    string `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	Size        int64  `xml:"size,attr,omitempty" json:"size,omitempty"`
	ContentType string `xml:"contentType,attr,omitempty" json:"contentType,omitempty"`
	Suffix      string `xml:"suffix,attr,omitempty" json:"suffix,omitempty"`
	Duration    int    `xml:"duration,attr,omitempty" json:"duration,omitempty"`
	BitRate     int    `xml:"bitRate,attr,omitempty" json:"bitRate,omitempty"`
	Path        string `xml:"path,attr,omitempty" json:"path,omitempty"`
	IsVideo     bool   `xml:"isVideo,attr" json:"isVideo"`
	PlayCount   int64  `xml:"playCount,attr,omitempty" json:"playCount,omitempty"`
	DiscNumber  int    `xml:"discNumber,attr,omitempty" json:"discNumber,omitempty"`
	Created     string `xml:"created,attr,omitempty" json:"created,omitempty"`
	Starred     string `xml:"starred,attr,omitempty" json:"starred,omitempty"`
	UserRating  int    `xml:"userRating,attr,omitempty" json:"userRating,omitempty"`
	AlbumID     string `xml:"albumId,attr,omitempty" json:"albumId,omitempty"`
	ArtistID    string `xml:"artistId,attr,omitempty" json:"artistId,omitempty"`
	Type        string `xml:"type,attr,omitempty" json:"type,omitempty"`
	// OpenSubsonic.
	Played             string       `xml:"played,attr,omitempty" json:"played,omitempty"`
	BPM                int          `xml:"bpm,attr" json:"bpm"`
	SamplingRate       int          `xml:"samplingRate,attr,omitempty" json:"samplingRate,omitempty"`
	BitDepth           int          `xml:"bitDepth,attr,omitempty" json:"bitDepth,omitempty"`
	ChannelCount       int          `xml:"channelCount,attr,omitempty" json:"channelCount,omitempty"`
	MusicBrainzID      string       `xml:"musicBrainzId,attr,omitempty" json:"musicBrainzId,omitempty"`
	SortName           string       `xml:"sortName,attr,omitempty" json:"sortName,omitempty"`
	MediaType          string       `xml:"mediaType,attr,omitempty" json:"mediaType,omitempty"`
	DisplayArtist      string       `xml:"displayArtist,attr,omitempty" json:"displayArtist,omitempty"`
	DisplayAlbumArtist string       `xml:"displayAlbumArtist,attr,omitempty" json:"displayAlbumArtist,omitempty"`
	Genres             []ItemGenre  `xml:"genres" json:"genres,omitempty"`
	Artists            []ItemArtist `xml:"artists" json:"artists,omitempty"`
	AlbumArtists       []ItemArtist `xml:"albumArtists" json:"albumArtists,omitempty"`
}

type AlbumList struct {
	Album []Child `xml:"album" json:"album,omitempty"`
}

type AlbumList2 struct {
	Album []AlbumID3 `xml:"album" json:"album,omitempty"`
}

type Songs struct {
	Song []Child `xml:"song" json:"song,omitempty"`
}

// LyricsText is the answer of getLyrics: plain text.
type LyricsText struct {
	Artist string `xml:"artist,attr,omitempty" json:"artist,omitempty"`
	Title  string `xml:"title,attr,omitempty" json:"title,omitempty"`
	Value  string `xml:",chardata" json:"value"`
}

// LyricsList is the answer of getLyricsBySongId (OpenSubsonic).
type LyricsList struct {
	StructuredLyrics []StructuredLyrics `xml:"structuredLyrics" json:"structuredLyrics"`
}

type StructuredLyrics struct {
	Lang          string      `xml:"lang,attr" json:"lang"`
	Synced        bool        `xml:"synced,attr" json:"synced"`
	DisplayArtist string      `xml:"displayArtist,attr,omitempty" json:"displayArtist,omitempty"`
	DisplayTitle  string      `xml:"displayTitle,attr,omitempty" json:"displayTitle,omitempty"`
	Offset        int64       `xml:"offset,attr,omitempty" json:"offset,omitempty"`
	Line          []LyricLine `xml:"line" json:"line"`
}

// LyricLine is one line; Start (milliseconds) is only there for synced lyrics.
type LyricLine struct {
	Start *int64 `xml:"start,attr,omitempty" json:"start,omitempty"`
	Value string `xml:",chardata" json:"value"`
}

// PlayQueue is the saved play queue. Current is the id of the current song.
type PlayQueue struct {
	Current   string  `xml:"current,attr,omitempty" json:"current,omitempty"`
	Position  int64   `xml:"position,attr,omitempty" json:"position,omitempty"`
	Username  string  `xml:"username,attr" json:"username"`
	Changed   string  `xml:"changed,attr" json:"changed"`
	ChangedBy string  `xml:"changedBy,attr" json:"changedBy"`
	Entry     []Child `xml:"entry" json:"entry,omitempty"`
}

// PlayQueueByIndex is the same with the current song given by its place in the queue.
type PlayQueueByIndex struct {
	CurrentIndex *int    `xml:"currentIndex,attr,omitempty" json:"currentIndex,omitempty"`
	Position     int64   `xml:"position,attr,omitempty" json:"position,omitempty"`
	Username     string  `xml:"username,attr" json:"username"`
	Changed      string  `xml:"changed,attr" json:"changed"`
	ChangedBy    string  `xml:"changedBy,attr" json:"changedBy"`
	Entry        []Child `xml:"entry" json:"entry,omitempty"`
}

type Bookmarks struct {
	Bookmark []Bookmark `xml:"bookmark" json:"bookmark,omitempty"`
}

type Bookmark struct {
	Position int64  `xml:"position,attr" json:"position"`
	Username string `xml:"username,attr" json:"username"`
	Comment  string `xml:"comment,attr,omitempty" json:"comment,omitempty"`
	Created  string `xml:"created,attr" json:"created"`
	Changed  string `xml:"changed,attr" json:"changed"`
	Entry    Child  `xml:"entry" json:"entry"`
}

// Playlist is a playlist without its songs.
type Playlist struct {
	ID        string `xml:"id,attr" json:"id"`
	Name      string `xml:"name,attr" json:"name"`
	Comment   string `xml:"comment,attr,omitempty" json:"comment,omitempty"`
	Owner     string `xml:"owner,attr,omitempty" json:"owner,omitempty"`
	Public    bool   `xml:"public,attr" json:"public"`
	SongCount int    `xml:"songCount,attr" json:"songCount"`
	Duration  int    `xml:"duration,attr" json:"duration"`
	Created   string `xml:"created,attr" json:"created"`
	Changed   string `xml:"changed,attr" json:"changed"`
	CoverArt  string `xml:"coverArt,attr,omitempty" json:"coverArt,omitempty"`
	// OpenSubsonic: true if the person can't change the playlist (mixes,
	// playlists of others).
	Readonly bool `xml:"readonly,attr,omitempty" json:"readonly,omitempty"`
}

type Playlists struct {
	Playlist []Playlist `xml:"playlist" json:"playlist,omitempty"`
}

type PlaylistWithSongs struct {
	Playlist
	Entry []Child `xml:"entry" json:"entry,omitempty"`
}

// NowPlaying is the answer of getNowPlaying.
type NowPlaying struct {
	Entry []NowPlayingEntry `xml:"entry" json:"entry,omitempty"`
}

// NowPlayingEntry is a song somebody is listening to.
type NowPlayingEntry struct {
	Child
	Username   string `xml:"username,attr" json:"username"`
	MinutesAgo int    `xml:"minutesAgo,attr" json:"minutesAgo"`
	PlayerID   int    `xml:"playerId,attr" json:"playerId"`
	PlayerName string `xml:"playerName,attr,omitempty" json:"playerName,omitempty"`
}

// Starred is the folder-style answer of getStarred.
type Starred struct {
	Artist []Artist `xml:"artist" json:"artist,omitempty"`
	Album  []Child  `xml:"album" json:"album,omitempty"`
	Song   []Child  `xml:"song" json:"song,omitempty"`
}

// Starred2 is the tag-based answer of getStarred2.
type Starred2 struct {
	Artist []ArtistID3 `xml:"artist" json:"artist,omitempty"`
	Album  []AlbumID3  `xml:"album" json:"album,omitempty"`
	Song   []Child     `xml:"song" json:"song,omitempty"`
}

// SearchResult is the answer of the deprecated search.
type SearchResult struct {
	Offset    int     `xml:"offset,attr" json:"offset"`
	TotalHits int     `xml:"totalHits,attr" json:"totalHits"`
	Match     []Child `xml:"match" json:"match,omitempty"`
}

// SearchResult2 is the folder-style answer of search2.
type SearchResult2 struct {
	Artist []Artist `xml:"artist" json:"artist,omitempty"`
	Album  []Child  `xml:"album" json:"album,omitempty"`
	Song   []Child  `xml:"song" json:"song,omitempty"`
}

// SearchResult3 is the tag-based answer of search3.
type SearchResult3 struct {
	Artist []ArtistID3 `xml:"artist" json:"artist,omitempty"`
	Album  []AlbumID3  `xml:"album" json:"album,omitempty"`
	Song   []Child     `xml:"song" json:"song,omitempty"`
}

type ArtistInfoBase struct {
	Biography      string `xml:"biography,omitempty" json:"biography,omitempty"`
	MusicBrainzID  string `xml:"musicBrainzId,omitempty" json:"musicBrainzId,omitempty"`
	LastFMURL      string `xml:"lastFmUrl,omitempty" json:"lastFmUrl,omitempty"`
	SmallImageURL  string `xml:"smallImageUrl,omitempty" json:"smallImageUrl,omitempty"`
	MediumImageURL string `xml:"mediumImageUrl,omitempty" json:"mediumImageUrl,omitempty"`
	LargeImageURL  string `xml:"largeImageUrl,omitempty" json:"largeImageUrl,omitempty"`
}

type ArtistInfo struct {
	ArtistInfoBase
	SimilarArtist []Artist `xml:"similarArtist" json:"similarArtist,omitempty"`
}

type ArtistInfo2 struct {
	ArtistInfoBase
	SimilarArtist []ArtistID3 `xml:"similarArtist" json:"similarArtist,omitempty"`
}

type AlbumInfo struct {
	Notes          string `xml:"notes,omitempty" json:"notes,omitempty"`
	MusicBrainzID  string `xml:"musicBrainzId,omitempty" json:"musicBrainzId,omitempty"`
	LastFMURL      string `xml:"lastFmUrl,omitempty" json:"lastFmUrl,omitempty"`
	SmallImageURL  string `xml:"smallImageUrl,omitempty" json:"smallImageUrl,omitempty"`
	MediumImageURL string `xml:"mediumImageUrl,omitempty" json:"mediumImageUrl,omitempty"`
	LargeImageURL  string `xml:"largeImageUrl,omitempty" json:"largeImageUrl,omitempty"`
}

// User describes an account and what it may do.
type User struct {
	Username            string `xml:"username,attr" json:"username"`
	Email               string `xml:"email,attr,omitempty" json:"email,omitempty"`
	ScrobblingEnabled   bool   `xml:"scrobblingEnabled,attr" json:"scrobblingEnabled"`
	AdminRole           bool   `xml:"adminRole,attr" json:"adminRole"`
	SettingsRole        bool   `xml:"settingsRole,attr" json:"settingsRole"`
	DownloadRole        bool   `xml:"downloadRole,attr" json:"downloadRole"`
	UploadRole          bool   `xml:"uploadRole,attr" json:"uploadRole"`
	PlaylistRole        bool   `xml:"playlistRole,attr" json:"playlistRole"`
	CoverArtRole        bool   `xml:"coverArtRole,attr" json:"coverArtRole"`
	CommentRole         bool   `xml:"commentRole,attr" json:"commentRole"`
	PodcastRole         bool   `xml:"podcastRole,attr" json:"podcastRole"`
	StreamRole          bool   `xml:"streamRole,attr" json:"streamRole"`
	JukeboxRole         bool   `xml:"jukeboxRole,attr" json:"jukeboxRole"`
	ShareRole           bool   `xml:"shareRole,attr" json:"shareRole"`
	VideoConversionRole bool   `xml:"videoConversionRole,attr" json:"videoConversionRole"`
	Folder              []int  `xml:"folder" json:"folder,omitempty"`
}

type Users struct {
	User []User `xml:"user" json:"user,omitempty"`
}

type OpenSubsonicExtension struct {
	Name     string `xml:"name,attr" json:"name"`
	Versions []int  `xml:"versions" json:"versions"`
}

// callbackRe limits JSONP callbacks to a safe set of characters.
var callbackRe = regexp.MustCompile(`^[A-Za-z0-9_.$]{1,128}$`)

// newResponse starts an envelope for the given format.
func newResponse(version string) *Response {
	return &Response{Status: "ok", Version: APIVersion, Type: "fjolka", ServerVersion: version, OpenSubsonic: true}
}

// write encodes resp in the format the request asked for: XML by default,
// f=json, or f=jsonp with a callback. Larger bodies are gzip-compressed for
// clients that accept it.
func write(w http.ResponseWriter, r *http.Request, p params, resp *Response) {
	writeStatus(w, r, p, resp, http.StatusOK)
}

// writeStatus is write with an HTTP status other than 200.
func writeStatus(w http.ResponseWriter, r *http.Request, p params, resp *Response, status int) {
	var body []byte
	var ctype string
	var err error
	switch strings.ToLower(p.str("f")) {
	case "json":
		body, err = json.Marshal(map[string]*Response{"subsonic-response": resp})
		ctype = "application/json; charset=utf-8"
	case "jsonp":
		cb := p.str("callback")
		if !callbackRe.MatchString(cb) {
			resp = &Response{Status: "failed", Version: APIVersion, Type: resp.Type, ServerVersion: resp.ServerVersion, OpenSubsonic: true,
				Error: &Error{CodeMissingParam, "Required parameter is missing: callback"}}
			body, err = json.Marshal(map[string]*Response{"subsonic-response": resp})
			ctype = "application/json; charset=utf-8"
			break
		}
		var raw []byte
		raw, err = json.Marshal(map[string]*Response{"subsonic-response": resp})
		body = append(append(append([]byte(cb), '('), raw...), ')', ';')
		ctype = "application/javascript; charset=utf-8"
	default:
		var buf bytes.Buffer
		buf.WriteString(xml.Header)
		err = xml.NewEncoder(&buf).Encode(resp)
		body = buf.Bytes()
		ctype = "text/xml; charset=utf-8"
	}
	if err != nil {
		http.Error(w, "encoding failed", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Cache-Control", "no-store")
	h.Add("Vary", "Accept-Encoding")
	if len(body) > 1024 && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		var zbuf bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&zbuf, gzip.BestSpeed)
		_, _ = zw.Write(body)
		if zw.Close() == nil {
			body = zbuf.Bytes()
			h.Set("Content-Encoding", "gzip")
		}
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body) //nolint:gosec // encoded XML or JSON; a JSONP callback is limited by callbackRe
}
