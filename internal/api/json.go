package api

import (
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// writeJSON sends v with a weak ETag; clients revalidate and get 304 when
// nothing changed.
func writeJSON(w http.ResponseWriter, r *http.Request, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "encoding failed")
		return
	}
	h := fnv.New64a()
	h.Write(body)
	etag := `W/"` + strconv.FormatUint(h.Sum64(), 36) + `"`
	hdr := w.Header()
	hdr.Set("Content-Type", "application/json; charset=utf-8")
	if hdr.Get("Cache-Control") == "" {
		hdr.Set("Cache-Control", "private, no-cache")
	}
	hdr.Set("ETag", etag)
	if start, ok := r.Context().Value(ctxKey{}).(time.Time); ok {
		hdr.Set("Server-Timing", "app;dur="+strconv.FormatFloat(float64(time.Since(start).Microseconds())/1000, 'f', 1, 64))
	}
	if match := r.Header.Get("If-None-Match"); match != "" && strings.Contains(match, strings.TrimPrefix(etag, "W/")) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write(body) // nothing useful to do if the client went away
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// writeCode sends an error with a machine-readable code next to the message.
func writeCode(w http.ResponseWriter, status int, code, msg string) {
	writeCodeExtra(w, status, code, msg, nil)
}

// writeCodeExtra is writeCode with extra fields added to the object.
func writeCodeExtra(w http.ResponseWriter, status int, code, msg string, extra map[string]any) {
	body := map[string]any{"error": msg, "code": code}
	for k, v := range extra {
		body[k] = v
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// bodyRule says how readBody reads a request body.
type bodyRule struct {
	limit   int64  // largest body in bytes
	invalid string // error message for a body that cannot be read
	emptyOK bool   // an empty body is fine and leaves the value as it is
	strict  bool   // unknown fields are refused
}

// readBody reads the JSON body into v. If it cannot, it answers 400 and
// returns false.
func readBody(w http.ResponseWriter, r *http.Request, v any, rule bodyRule) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, rule.limit))
	if rule.strict {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(v); err != nil && (!rule.emptyOK || !errors.Is(err, io.EOF)) {
		writeError(w, http.StatusBadRequest, rule.invalid)
		return false
	}
	return true
}

// readJSON reads a JSON body of up to 64 KB.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return readBody(w, r, v, bodyRule{limit: 64 << 10, invalid: "invalid JSON body"})
}

// readPlaylistJSON is readJSON with room for a long list of song ids.
func readPlaylistJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return readBody(w, r, v, bodyRule{limit: maxPlaylistBody, invalid: "invalid JSON body"})
}

// decode reads a small JSON body, up to 16 KB.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	return readBody(w, r, v, bodyRule{limit: 16 << 10, invalid: "invalid request body"})
}

// decodeOptional is decode for a body that may be empty.
func decodeOptional(w http.ResponseWriter, r *http.Request, v any) bool {
	return readBody(w, r, v, bodyRule{limit: 16 << 10, invalid: "invalid request body", emptyOK: true})
}

// decodeSmall reads a JSON body of a few fields, up to 1 KB.
func decodeSmall(w http.ResponseWriter, r *http.Request, v any) bool {
	return readBody(w, r, v, bodyRule{limit: 1 << 10, invalid: "invalid request body"})
}

// decodeSmallOptional is decodeSmall for a body that may be empty.
func decodeSmallOptional(w http.ResponseWriter, r *http.Request, v any) bool {
	return readBody(w, r, v, bodyRule{limit: 1 << 10, invalid: "invalid request body", emptyOK: true})
}

// decodeStrict is decodeSmall that refuses unknown fields; invalid names the
// fields that are expected.
func decodeStrict(w http.ResponseWriter, r *http.Request, v any, invalid string) bool {
	return readBody(w, r, v, bodyRule{limit: 1 << 10, invalid: invalid, strict: true})
}
