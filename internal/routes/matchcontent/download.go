// SPDX-License-Identifier: AGPL-3.0-only

package matchcontent

import (
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/luskaner/ageAPIServer/internal/logger"
	"github.com/luskaner/ageAPIServer/internal/models"
	"github.com/luskaner/ageAPIServer/internal/routes/shared"
)

type fileMetadata struct {
	Filename string `json:"fileName"`
	Size     int    `json:"fileSize"`
	Path     string `json:"filePath"`
	CRC      string `json:"fileCRC"`
}

// Download implements GET /api/MatchContent/{matchId}. AoE2 DE expects JSON
// metadata here, then fetches the payload separately from filePath.
func Download(deps shared.Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cf, rc, ok := openFile(w, r, deps)
		if !ok {
			return
		}
		defer func() { _ = rc.Close() }()
		fileURL := shared.BaseURL(r, deps.PublicBaseURL, deps.PublicScheme) +
			"/api/MatchContent/" + strconv.FormatInt(int64(cf.Id), 10) + "/file/" + cf.MD5
		name := cf.OriginalFilename
		if name == "" {
			name = cf.Filename
		}
		w.Header().Set("Cache-Control", "no-store")
		shared.WriteJSON(w, http.StatusOK, struct {
			IsError bool           `json:"isError"`
			Files   []fileMetadata `json:"fileList"`
		}{Files: []fileMetadata{{Filename: name, Size: cf.Length, Path: fileURL, CRC: cf.CRC32}}})
	}
}

// DownloadFile serves only the indexed payload. The digest in the URL prevents
// stale metadata from downloading a replacement uploaded under the same id.
func DownloadFile(deps shared.Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cf, rc, ok := openFile(w, r, deps)
		if !ok {
			return
		}
		defer func() { _ = rc.Close() }()
		if !matchesFileKey(r.PathValue("hash"), cf) {
			shared.WriteError(w, http.StatusNotFound, shared.CodeNotFound, "not found")
			return
		}
		respondDownload(w, cf, rc)
	}
}

// matchesFileKey reports whether key names the current payload. Savegame
// downloads use the full MD5 from filePath. The AoE2 DE custom-scenario
// transfer requests <digest prefix><file name> instead, so accept that form
// too. The prefix still has to match the current digest, which keeps stale
// metadata from downloading a replacement uploaded under the same match id.
func matchesFileKey(key string, cf *models.CustomFile) bool {
	if key == cf.MD5 {
		return true
	}
	// The router lowercases the request path before the mux sees it, so the
	// file name in key arrives in lowercase.
	lowerKey := strings.ToLower(key)
	for _, name := range []string{cf.OriginalFilename, cf.Filename} {
		if name == "" {
			continue
		}
		if prefix, ok := strings.CutSuffix(lowerKey, strings.ToLower(name)); ok && prefix != "" && strings.HasPrefix(cf.MD5, prefix) {
			return true
		}
	}
	return false
}

func openFile(w http.ResponseWriter, r *http.Request, deps shared.Deps) (*models.CustomFile, io.ReadCloser, bool) {
	files := deps.MatchContent
	if files == nil || !files.Enabled() {
		shared.WriteError(w, http.StatusNotFound, shared.CodeNotFound, "not found")
		return nil, nil, false
	}
	id, err := strconv.ParseInt(r.PathValue("matchid"), 10, 32)
	if err != nil || id <= 0 {
		shared.WriteError(w, http.StatusNotFound, shared.CodeNotFound, "not found")
		return nil, nil, false
	}
	cf, rc, ok := files.Open(int32(id))
	if !ok {
		logger.Warn("Match file %d requested but not found", id)
		shared.WriteError(w, http.StatusNotFound, shared.CodeNotFound, "not found")
		return nil, nil, false
	}
	return cf, rc, true
}

// respondDownload streams the payload without encoding it as JSON or base64.
func respondDownload(w http.ResponseWriter, cf *models.CustomFile, rc io.ReadCloser) {
	w.Header().Set("Content-Type", cf.ContentType)
	w.Header().Set("Content-Length", strconv.Itoa(cf.Length))
	w.Header().Set("Content-Disposition", `attachment; filename="`+cf.Filename+`"`)
	w.Header().Set("Last-Modified", cf.Created.UTC().Format(http.TimeFormat))
	w.Header().Set("ETag", `"`+cf.MD5+`"`)
	if raw, err := hex.DecodeString(cf.MD5); err == nil {
		w.Header().Set("Content-MD5", base64.StdEncoding.EncodeToString(raw))
	}
	_, _ = io.Copy(w, rc)
}
