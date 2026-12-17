package downloadclient

import (
	"crypto/sha1" //nolint:gosec // BitTorrent v1 info hash is defined as SHA-1, not used for security
	"encoding/base32"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
)

// TorrentHash returns the info hash (lower case hex) of a .torrent file: the
// SHA-1 of the bencoded "info" dictionary, taken from the bytes as they are.
func TorrentHash(data []byte) (string, error) {
	if len(data) == 0 || data[0] != 'd' {
		return "", errors.New("not a torrent file")
	}
	i := 1
	for i < len(data) && data[i] != 'e' {
		kEnd, err := skip(data, i)
		if err != nil {
			return "", err
		}
		key, err := bstring(data, i)
		if err != nil {
			return "", err
		}
		vEnd, err := skip(data, kEnd)
		if err != nil {
			return "", err
		}
		if key == "info" {
			sum := sha1.Sum(data[kEnd:vEnd]) //nolint:gosec // BitTorrent v1 info hash is defined as SHA-1, not used for security
			return hex.EncodeToString(sum[:]), nil
		}
		i = vEnd
	}
	return "", errors.New("torrent has no info dictionary")
}

// MagnetHash returns the info hash (lower case hex) of a magnet link.
func MagnetHash(magnet string) string {
	_, q, ok := strings.Cut(magnet, "?")
	if !ok {
		return ""
	}
	vals, err := url.ParseQuery(q)
	if err != nil {
		return ""
	}
	for _, xt := range vals["xt"] {
		h, ok := strings.CutPrefix(strings.ToLower(xt), "urn:btih:")
		if !ok {
			continue
		}
		switch len(h) {
		case 40:
			if _, err := hex.DecodeString(h); err == nil {
				return h
			}
		case 32:
			if raw, err := base32.StdEncoding.DecodeString(strings.ToUpper(h)); err == nil {
				return hex.EncodeToString(raw)
			}
		}
	}
	return ""
}

// bstring reads the bencoded string at i.
func bstring(data []byte, i int) (string, error) {
	n, j, err := bint(data, i, ':')
	if err != nil || n < 0 || j+1+n > len(data) {
		return "", errors.New("bad bencode string")
	}
	return string(data[j+1 : j+1+n]), nil
}

// bint reads digits starting at i up to the terminator and returns the number and the terminator's index.
func bint(data []byte, i int, term byte) (n, at int, err error) {
	j := i
	for j < len(data) && data[j] >= '0' && data[j] <= '9' {
		n = n*10 + int(data[j]-'0')
		if n > 1<<30 {
			return 0, 0, errors.New("number too large")
		}
		j++
	}
	if j == i || j >= len(data) || data[j] != term {
		return 0, 0, errors.New("bad bencode number")
	}
	return n, j, nil
}

// skip returns the index just after the bencoded value starting at i.
func skip(data []byte, i int) (int, error) {
	return skipDepth(data, i, 0)
}

func skipDepth(data []byte, i, depth int) (int, error) {
	if i >= len(data) || depth > 32 {
		return 0, errors.New("bad bencode")
	}
	switch c := data[i]; {
	case c == 'i':
		j := i + 1
		if j < len(data) && data[j] == '-' {
			j++
		}
		_, at, err := bint(data, j, 'e')
		if err != nil {
			return 0, err
		}
		return at + 1, nil
	case c == 'l' || c == 'd':
		j := i + 1
		for j < len(data) && data[j] != 'e' {
			var err error
			if j, err = skipDepth(data, j, depth+1); err != nil {
				return 0, err
			}
		}
		if j >= len(data) {
			return 0, errors.New("bad bencode")
		}
		return j + 1, nil
	case c >= '0' && c <= '9':
		n, at, err := bint(data, i, ':')
		if err != nil || at+1+n > len(data) {
			return 0, errors.New("bad bencode string")
		}
		return at + 1 + n, nil
	}
	return 0, errors.New("bad bencode")
}
