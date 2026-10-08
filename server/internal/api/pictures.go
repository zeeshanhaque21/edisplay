package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"edisplay/internal/dashboard"
	"edisplay/internal/pictures"
)

// picStore opens the picture collection under the data directory on first use.
func (s *Server) picStore() (*pictures.Store, error) {
	s.picsOnce.Do(func() {
		if s.cfg.DataDir == "" {
			s.picsErr = errors.New("no data_dir configured")
			return
		}
		s.pics, s.picsErr = pictures.Open(s.cfg.DataDir + "/pictures")
	})
	return s.pics, s.picsErr
}

// picLocation is the zone whose midnight rotates the picture.
func (s *Server) picLocation() *time.Location {
	if s.cfg.Interactive.Loc != nil {
		return s.cfg.Interactive.Loc
	}
	if s.cfg.Loc != nil {
		return s.cfg.Loc
	}
	return time.UTC
}

type pictureList struct {
	Items   []pictures.Item `json:"items"`
	Current string          `json:"current"` // id shown on the dashboard today
	Width   int             `json:"width"`
	Height  int             `json:"height"`
}

// listPictures serves GET /api/pictures (admin).
func (s *Server) listPictures(w http.ResponseWriter, _ *http.Request) {
	st, err := s.picStore()
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := pictureList{Items: st.List(), Width: pictures.BoxW, Height: pictures.BoxH}
	if cur, ok := st.Pick(s.now().In(s.picLocation())); ok {
		out.Current = cur.ID
	}
	writeJSON(w, http.StatusOK, out)
}

// uploadPicture serves POST /api/pictures?fit=cover|contain (admin). The body is
// either a multipart form with a `file` field or the raw image.
func (s *Server) uploadPicture(w http.ResponseWriter, r *http.Request) {
	st, err := s.picStore()
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	fit := r.URL.Query().Get("fit")
	if fit == "" {
		fit = "cover"
	}
	data, name, err := readUpload(w, r)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	item, err := st.Add(name, data, fit)
	switch {
	case errors.Is(err, pictures.ErrFull):
		fail(w, http.StatusConflict, err.Error())
		return
	case err != nil && strings.Contains(err.Error(), "not a supported image"):
		fail(w, http.StatusUnsupportedMediaType, err.Error())
		return
	case err != nil:
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	s.log.Info("picture added", "id", item.ID, "name", item.Name)
	writeJSON(w, http.StatusOK, item)
}

// deletePicture serves DELETE /api/pictures/{id} (admin).
func (s *Server) deletePicture(w http.ResponseWriter, r *http.Request) {
	st, err := s.picStore()
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	switch err := st.Remove(r.PathValue("id")); {
	case errors.Is(err, pictures.ErrNotFound):
		fail(w, http.StatusNotFound, "no such picture")
	case err != nil:
		fail(w, http.StatusInternalServerError, err.Error())
	default:
		s.log.Info("picture removed", "id", r.PathValue("id"))
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	}
}

func (s *Server) writePicture(w http.ResponseWriter, id string) {
	st, err := s.picStore()
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	b, err := st.PNG(id)
	if errors.Is(err, pictures.ErrNotFound) {
		fail(w, http.StatusNotFound, "no such picture")
		return
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=86400, immutable")
	_, _ = w.Write(b)
}

// adminPicture serves GET /api/pictures/{id}/image (admin).
func (s *Server) adminPicture(w http.ResponseWriter, r *http.Request) {
	s.writePicture(w, r.PathValue("id"))
}

// devicePicture serves GET /api/dashboard/picture/{id} to an allowlisted device.
func (s *Server) devicePicture(w http.ResponseWriter, r *http.Request) {
	d, ok := s.interactiveDevice(w, r)
	if !ok {
		return
	}
	if !s.readLimiter.allow(d.ID) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "Too many requests.")
		return
	}
	s.writePicture(w, r.PathValue("id"))
}

// pictureSection is the dashboard's picture block: today's picture, or an honest
// unavailable state when nothing has been uploaded.
func (s *Server) pictureSection() any {
	st, err := s.picStore()
	if err != nil {
		return unavailableState("picture")
	}
	cur, ok := st.Pick(s.now().In(s.picLocation()))
	if !ok {
		return map[string]any{"status": dashboard.StatusUnavailable, "reason": "No pictures uploaded yet."}
	}
	return map[string]any{
		"status": dashboard.StatusOK, "id": cur.ID, "name": cur.Name,
		// Relative to the API base the device already uses, so the server's own
		// idea of its address never has to match what the device can reach.
		"path": "/dashboard/picture/" + cur.ID,
	}
}
