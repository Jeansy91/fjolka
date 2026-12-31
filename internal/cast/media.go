package cast

import (
	"fmt"
	"math"
	"net/url"
	"strconv"

	"github.com/jeansy91/fjolka/internal/library"
)

// DefaultAppID is Google's Default Media Receiver.
const DefaultAppID = "CC1AD845"

// FjolkaAppID is Fjolka's own Styled Media Receiver, registered in the Google
// Cast SDK Developer Console, so devices show "Fjolka". Its skin is
// website/public/cast/receiver.css. Empty means the default receiver.
const FjolkaAppID = "9CA6CB6F"

// Qualities are the stream qualities the web app offers.
var Qualities = map[string]int{"original": 320, "max": 320, "high": 256, "normal": 160, "low": 96}

// What a Chromecast plays as it is (see castSource in the web app).
var castTypes = map[string]string{
	"mp3": "audio/mpeg", "flac": "audio/flac", "m4a": "audio/mp4", "mp4": "audio/mp4", "aac": "audio/aac",
	"ogg": "audio/ogg", "oga": "audio/ogg", "opus": "audio/ogg", "wav": "audio/wav",
}

type source struct {
	path, contentType string
	transcoded        bool
	// offset is where a transcode starts in the track, in seconds.
	offset float64
}

// pickSource follows the web app: the original when the listener wants
// original quality and the receiver can play it, otherwise an MP3.
func pickSource(t library.Track, quality string, canTranscode, force bool, start float64) source {
	base := "/tracks/" + strconv.FormatInt(t.ID, 10) + "/stream"
	original := castTypes[t.Format]
	if (quality == "original" && original != "" && !force) || !canTranscode {
		if original == "" {
			original = "audio/mpeg"
		}
		return source{path: base, contentType: original}
	}
	kbps, ok := Qualities[quality]
	if !ok {
		kbps = 320
	}
	q := url.Values{"format": {"mp3"}, "bitrate": {strconv.Itoa(kbps)}}
	offset := math.Max(0, math.Round(start*10)/10)
	if offset > 0 {
		q.Set("start", fmt.Sprintf("%.1f", offset))
	}
	return source{path: base + "?" + q.Encode(), contentType: "audio/mpeg", transcoded: true, offset: offset}
}

type image struct {
	URL string `json:"url"`
}

type metadata struct {
	MetadataType int     `json:"metadataType"` // 3: music track
	Title        string  `json:"title"`
	Artist       string  `json:"artist"`
	AlbumName    string  `json:"albumName"`
	AlbumArtist  string  `json:"albumArtist,omitempty"`
	Images       []image `json:"images,omitempty"`
}

type mediaInfo struct {
	ContentID   string    `json:"contentId"`
	ContentType string    `json:"contentType,omitempty"`
	StreamType  string    `json:"streamType,omitempty"`
	Duration    float64   `json:"duration,omitempty"`
	Metadata    *metadata `json:"metadata,omitempty"`
}

func coverPath(t library.Track) string {
	return "/albums/" + strconv.FormatInt(t.Album.ID, 10) + "/cover?size=512&v=" + strconv.Itoa(t.CoverRev)
}
