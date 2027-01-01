package api

import (
	"encoding/json"
	"net/http"

	"github.com/jeansy91/fjolka/internal/acquisition"
	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/release"
)

// downloadRoutes registers the routes of this file.
func (s *Server) downloadRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/downloads", s.authed(s.acqRoute(s.downloads)))
	mux.HandleFunc("GET /api/settings/prowlarr", s.admin(s.acqRoute(s.prowlarrConfig)))
	mux.HandleFunc("PUT /api/settings/prowlarr", s.admin(s.acqRoute(s.setProwlarrConfig)))
	mux.HandleFunc("POST /api/settings/prowlarr/test", s.admin(s.acqRoute(s.testProwlarr)))
	mux.HandleFunc("GET /api/download-clients", s.admin(s.acqRoute(s.downloadClients)))
	mux.HandleFunc("POST /api/download-clients", s.admin(s.acqRoute(s.createDownloadClient)))
	mux.HandleFunc("POST /api/download-clients/test", s.admin(s.acqRoute(s.testDownloadClient)))
	mux.HandleFunc("PATCH /api/download-clients/{id}", s.admin(s.acqRoute(s.updateDownloadClient)))
	mux.HandleFunc("DELETE /api/download-clients/{id}", s.admin(s.acqRoute(s.deleteDownloadClient)))
	mux.HandleFunc("GET /api/quality-profiles", s.admin(s.acqRoute(s.qualityProfiles)))
	mux.HandleFunc("POST /api/quality-profiles", s.admin(s.acqRoute(s.createQualityProfile)))
	mux.HandleFunc("PATCH /api/quality-profiles/{id}", s.admin(s.acqRoute(s.updateQualityProfile)))
	mux.HandleFunc("DELETE /api/quality-profiles/{id}", s.admin(s.acqRoute(s.deleteQualityProfile)))
	mux.HandleFunc("POST /api/quality-profiles/{id}/default", s.admin(s.acqRoute(s.defaultQualityProfile)))
	mux.HandleFunc("DELETE /api/downloads/{id}", s.admin(s.acqRoute(s.cancelDownload)))
	mux.HandleFunc("GET /api/settings/import", s.admin(s.acqRoute(s.importSettings)))
	mux.HandleFunc("PUT /api/settings/import", s.admin(s.acqRoute(s.setImportSettings)))
	mux.HandleFunc("POST /api/settings/import/preview", s.admin(s.acqRoute(s.previewImportTemplate)))
	mux.HandleFunc("GET /api/imports", s.admin(s.acqRoute(s.importReview)))
	mux.HandleFunc("POST /api/downloads/{id}/import", s.admin(s.acqRoute(s.importWith)))
	mux.HandleFunc("POST /api/downloads/{id}/recheck", s.admin(s.acqRoute(s.recheckImport)))
	mux.HandleFunc("POST /api/downloads/{id}/discard", s.admin(s.acqRoute(s.discardImport)))
	mux.HandleFunc("POST /api/wanted/{mbid}/search", s.admin(s.acqRoute(s.searchWanted)))
	mux.HandleFunc("POST /api/wanted/{mbid}/grab", s.admin(s.acqRoute(s.grabWanted)))
	mux.HandleFunc("POST /api/wanted/{mbid}/retry", s.admin(s.acqRoute(s.retryWanted)))
	mux.HandleFunc("PUT /api/wanted/{mbid}/profile", s.admin(s.acqRoute(s.setWantedProfile)))
}

// prowlarrConfig is how Prowlarr is set up (admin). The key is never returned.
//
//	GET /api/settings/prowlarr → {"url", "apiKeySet", "enabled"}
func (s *Server) prowlarrConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.acq.ProwlarrConfig(r.Context())
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, cfg)
}

// setProwlarrConfig changes it; fields that are missing stay as they are.
//
//	PUT /api/settings/prowlarr {"url", "apiKey", "clearApiKey", "enabled"}
func (s *Server) setProwlarrConfig(w http.ResponseWriter, r *http.Request) {
	var in acquisition.ProwlarrInput
	if !decode(w, r, &in) {
		return
	}
	cfg, err := s.acq.SetProwlarrConfig(r.Context(), in)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	writeJSON(w, r, cfg)
}

// testProwlarr checks a connection. It always answers 200: "ok": false says what is wrong.
//
//	POST /api/settings/prowlarr/test {"url", "apiKey"}  (empty = the saved ones)
func (s *Server) testProwlarr(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL    string `json:"url"`
		APIKey string `json:"apiKey"`
	}
	if !decode(w, r, &in) {
		return
	}
	res, err := s.acq.TestProwlarr(r.Context(), in.URL, in.APIKey)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, res)
}

// downloadClients lists the download clients (admin). Secrets are never returned.
//
//	GET /api/download-clients
func (s *Server) downloadClients(w http.ResponseWriter, r *http.Request) {
	items, err := s.acq.DownloadClients(r.Context())
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items})
}

// createDownloadClient adds one.
//
//	POST /api/download-clients {"kind": "qbittorrent"|"sabnzbd", "name", "url", "username", "secret", "category", "savePath", "enabled", "priority"}
func (s *Server) createDownloadClient(w http.ResponseWriter, r *http.Request) {
	var in acquisition.ClientInput
	if !decode(w, r, &in) {
		return
	}
	c, err := s.acq.CreateDownloadClient(r.Context(), in)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(c)
}

// updateDownloadClient changes one; missing fields stay, an empty secret stays.
//
//	PATCH /api/download-clients/{id}
func (s *Server) updateDownloadClient(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var in acquisition.ClientInput
	if !decode(w, r, &in) {
		return
	}
	c, err := s.acq.UpdateDownloadClient(r.Context(), id, in)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	writeJSON(w, r, c)
}

// deleteDownloadClient removes one.
//
//	DELETE /api/download-clients/{id}
func (s *Server) deleteDownloadClient(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.acq.DeleteDownloadClient(r.Context(), id); err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// testDownloadClient checks a connection with the values from the form; with
// an "id", fields that are empty come from the saved client. Answers 200 with "ok".
//
//	POST /api/download-clients/test {"id", "kind", "url", "username", "secret", "category"}
func (s *Server) testDownloadClient(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID int64 `json:"id"`
		acquisition.ClientInput
	}
	if !decode(w, r, &in) {
		return
	}
	res, err := s.acq.TestDownloadClient(r.Context(), in.ID, in.ClientInput)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, res)
}

// qualityProfiles lists the profiles and the formats they can allow (admin).
//
//	GET /api/quality-profiles → {"items": [...], "formats": [{"code", "label", "lossless", "maxAlbumBytes"}]}
//
// maxAlbumBytes is the usual largest size of an album in that format, which a
// profile's "maxSizePercent" scales.
func (s *Server) qualityProfiles(w http.ResponseWriter, r *http.Request) {
	items, err := s.acq.Profiles(r.Context())
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	type format struct {
		release.FormatInfo
		MaxAlbumBytes int64 `json:"maxAlbumBytes"`
	}
	formats := make([]format, len(release.Formats))
	for i, f := range release.Formats {
		formats[i] = format{f, release.MaxAlbumBytes(f.Code)}
	}
	writeJSON(w, r, map[string]any{"items": items, "formats": formats})
}

// POST /api/quality-profiles {"name", "formats", "cutoff", "minSeeders", "preferredWords", "ignoredWords", "upgrade", "preferExplicit", "maxSizePercent"}
func (s *Server) createQualityProfile(w http.ResponseWriter, r *http.Request) {
	var in acquisition.ProfileInput
	if !decode(w, r, &in) {
		return
	}
	p, err := s.acq.CreateProfile(r.Context(), in)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(p)
}

// PATCH /api/quality-profiles/{id}
func (s *Server) updateQualityProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var in acquisition.ProfileInput
	if !decode(w, r, &in) {
		return
	}
	p, err := s.acq.UpdateProfile(r.Context(), id, in)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	writeJSON(w, r, p)
}

// DELETE /api/quality-profiles/{id}
func (s *Server) deleteQualityProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.acq.DeleteProfile(r.Context(), id); err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// POST /api/quality-profiles/{id}/default
func (s *Server) defaultQualityProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.acq.SetDefaultProfile(r.Context(), id); err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// downloads lists active and recent downloads: all of them for admins, those of
// their own wishes for members (without release, indexer, client and error details).
//
//	GET /api/downloads?filter=active|failed|done|past&limit=&cursor= → {"items": [...], "next": "<cursor>", "total": 0}
//
// "past" lists the imported, failed and set aside ones.
// A page has 100 downloads unless a limit (at most 500) says otherwise.
func (s *Server) downloads(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var who int64
	if !u.IsAdmin() {
		who = u.ID
	}
	q := r.URL.Query()
	page, err := s.acq.DownloadsPage(r.Context(), acquisition.DownloadOptions{UserID: who, Limit: queryInt(r, "limit"), Cursor: q.Get("cursor"), Filter: q.Get("filter")})
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	if !u.IsAdmin() {
		for i := range page.Items {
			page.Items[i] = page.Items[i].Redact()
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, page)
}

// cancelDownload stops a download, removes it from the client and blocklists the release (admin).
//
//	DELETE /api/downloads/{id}?files=1
func (s *Server) cancelDownload(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.acq.CancelDownload(r.Context(), id, r.URL.Query().Get("files") == "1"); err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// searchWanted searches for releases of a wanted album and returns all of them
// with score and rejection reasons (admin). It can take a while.
//
//	POST /api/wanted/{mbid}/search
func (s *Server) searchWanted(w http.ResponseWriter, r *http.Request) {
	res, err := s.acq.SearchAlbum(r.Context(), r.PathValue("mbid"))
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, res)
}

// grabWanted sends a result of the last search to a download client (admin).
//
//	POST /api/wanted/{mbid}/grab {"indexerId": 3, "guid": "..."}
func (s *Server) grabWanted(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IndexerID int    `json:"indexerId"`
		GUID      string `json:"guid"`
	}
	if !decode(w, r, &in) {
		return
	}
	d, err := s.acq.Grab(r.Context(), r.PathValue("mbid"), in.IndexerID, in.GUID)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(d)
}

// retryWanted searches an album again now (admin); "clearBlocklist" allows
// releases that failed before.
//
//	POST /api/wanted/{mbid}/retry {"clearBlocklist": false}
func (s *Server) retryWanted(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ClearBlocklist bool `json:"clearBlocklist"`
	}
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	if err := s.acq.Retry(r.Context(), r.PathValue("mbid"), in.ClearBlocklist); err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setWantedProfile picks the quality profile of an album; null means the default (admin).
//
//	PUT /api/wanted/{mbid}/profile {"profileId": 2}
func (s *Server) setWantedProfile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProfileID *int64 `json:"profileId"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.acq.SetWantedProfile(r.Context(), r.PathValue("mbid"), in.ProfileID); err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// importSettings returns how finished downloads are imported and whether the
// library can be written to (admin).
//
//	GET /api/settings/import → {"modeTorrent", "modeUsenet", "template", "removeFromClient", "clearHistory", "deleteIncomplete", "library": {"path", "status"}, "placeholders", "defaultTemplate"}
func (s *Server) importSettings(w http.ResponseWriter, r *http.Request) {
	info, err := s.acq.ImportInfo(r.Context())
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, info)
}

// setImportSettings changes them; fields that are missing stay as they are.
//
//	PUT /api/settings/import {"modeTorrent", "modeUsenet", "template", "removeFromClient", "clearHistory", "deleteIncomplete"}
func (s *Server) setImportSettings(w http.ResponseWriter, r *http.Request) {
	var in acquisition.ImportInput
	if !decode(w, r, &in) {
		return
	}
	info, err := s.acq.SetImportSettings(r.Context(), in)
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	writeJSON(w, r, info)
}

// previewImportTemplate shows what a template makes of two example albums. It answers 200 with "ok": false for a bad template.
//
//	POST /api/settings/import/preview {"template", "replacements"?}
func (s *Server) previewImportTemplate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Template     string                 `json:"template"`
		Replacements *importer.Replacements `json:"replacements"`
	}
	if !decode(w, r, &in) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, acquisition.PreviewTemplate(in.Template, in.Replacements))
}

// importReview lists downloads whose import waits for a decision, with what was compared (admin).
//
//	GET /api/imports
func (s *Server) importReview(w http.ResponseWriter, r *http.Request) {
	items, err := s.acq.ImportReview(r.Context())
	if err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]any{"items": items})
}

// importWith imports a blocked download with the release an admin picked (admin).
//
//	POST /api/downloads/{id}/import {"releaseMbid"}
func (s *Server) importWith(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	var in struct {
		ReleaseMBID string `json:"releaseMbid"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := s.acq.ImportWith(r.Context(), id, in.ReleaseMBID); err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// recheckImport lets the importer look at a blocked download again (admin).
//
//	POST /api/downloads/{id}/recheck
func (s *Server) recheckImport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.acq.RecheckImport(r.Context(), id); err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// discardImport drops a blocked download: the release is blocklisted and removed
// from its client with its files, and the album is searched again (admin).
//
//	POST /api/downloads/{id}/discard
func (s *Server) discardImport(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.acq.DiscardImport(r.Context(), id); err != nil {
		s.acqFail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
