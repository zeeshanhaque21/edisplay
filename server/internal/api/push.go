package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"edisplay/internal/render"
)

const maxImageBytes = 12 << 20

// pushed is a picture an admin put on a device. It replaces the playlist until it expires or is cleared.
type pushed struct {
	Name     string              `json:"name"`
	Opts     render.ImageOptions `json:"options"`
	At       time.Time           `json:"at"`
	Until    time.Time           `json:"until,omitempty"` // zero = until cleared
	original []byte
	profile  string        // profile the cached frame was made for
	frame    *render.Frame // cached encode
}

// pushInfo is the public view.
type pushInfo struct {
	Name  string              `json:"name"`
	At    time.Time           `json:"at"`
	Until *time.Time          `json:"until,omitempty"`
	Opts  render.ImageOptions `json:"options"`
}

// pushStore keeps one pushed image per device, mirrored to dir so a restart does not lose it.
type pushStore struct {
	mu  sync.Mutex
	dir string
	m   map[string]*pushed
}

func newPushStore(dir string) *pushStore {
	s := &pushStore{dir: dir, m: map[string]*pushed{}}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		meta, err1 := os.ReadFile(filepath.Join(dir, id+".json"))
		img, err2 := os.ReadFile(filepath.Join(dir, id+".img"))
		var p pushed
		if err1 != nil || err2 != nil || json.Unmarshal(meta, &p) != nil {
			continue
		}
		p.original = img
		s.m[id] = &p
	}
	return s
}

func (s *pushStore) persist(id string, p *pushed) error {
	if s.dir == "" {
		return nil
	}
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	meta, _ := json.Marshal(p)
	if err := os.WriteFile(filepath.Join(s.dir, id+".img"), p.original, 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dir, id+".json"), meta, 0o600)
}

func (s *pushStore) set(id string, p *pushed) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[id] = p
	return s.persist(id, p)
}

func (s *pushStore) clear(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.m[id]
	delete(s.m, id)
	if s.dir != "" {
		os.Remove(filepath.Join(s.dir, id+".json"))
		os.Remove(filepath.Join(s.dir, id+".img"))
	}
	return ok
}

// active returns the live pushed image, dropping it if it has expired.
func (s *pushStore) active(id string, now time.Time) (*pushed, bool) {
	s.mu.Lock()
	p, ok := s.m[id]
	s.mu.Unlock()
	if !ok {
		return nil, false
	}
	if !p.Until.IsZero() && now.After(p.Until) {
		s.clear(id)
		return nil, false
	}
	return p, true
}

func (p *pushed) info() *pushInfo {
	i := &pushInfo{Name: p.Name, At: p.At, Opts: p.Opts}
	if !p.Until.IsZero() {
		u := p.Until
		i.Until = &u
	}
	return i
}

// frameFor encodes the pushed picture for profile pr, reusing the cache while the profile is unchanged.
func (s *pushStore) frameFor(p *pushed, pr render.Profile) (*render.Frame, error) {
	s.mu.Lock()
	if p.frame != nil && p.profile == pr.Name {
		f := p.frame
		s.mu.Unlock()
		return f, nil
	}
	orig, opts := p.original, p.Opts
	s.mu.Unlock()
	img, err := render.DecodeImage(bytes.NewReader(orig))
	if err != nil {
		return nil, err
	}
	g, err := render.FromImage(pr, img, opts)
	if err != nil {
		return nil, err
	}
	f, err := render.Encode(pr, g)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	p.frame, p.profile = f, pr.Name
	s.mu.Unlock()
	return f, nil
}

// readUpload accepts a raw image body or a multipart form with a `file` field.
func readUpload(w http.ResponseWriter, r *http.Request) (data []byte, name string, err error) {
	body := http.MaxBytesReader(w, r.Body, maxImageBytes)
	ct, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct == "multipart/form-data" {
		mr := multipart.NewReader(body, params["boundary"])
		for {
			part, perr := mr.NextPart()
			if errors.Is(perr, io.EOF) {
				return nil, "", errors.New("multipart form has no `file` field")
			}
			if perr != nil {
				return nil, "", perr
			}
			if part.FormName() == "file" {
				data, err = io.ReadAll(part)
				return data, part.FileName(), err
			}
		}
	}
	data, err = io.ReadAll(body)
	if err != nil {
		return nil, "", errors.New("image is larger than 12 MB")
	}
	return data, r.URL.Query().Get("name"), nil
}

func optionsFromQuery(r *http.Request) (render.ImageOptions, error) {
	q := r.URL.Query()
	o := render.ImageOptions{Fit: q.Get("fit"), Dither: q.Get("dither")}
	if v := q.Get("invert"); v != "" {
		o.Invert = v == "1" || v == "true"
	}
	if v := q.Get("auto_level"); v != "" {
		b := v == "1" || v == "true"
		o.AutoLevel = &b
	}
	return o, o.Normalize()
}

// previewImage converts an upload for a profile without storing it, so a UI can show the result live.
func (s *Server) previewConversion(w http.ResponseWriter, r *http.Request) {
	pn := r.URL.Query().Get("profile")
	if pn == "" {
		pn = s.cfg.DefaultProfile
	}
	pr, ok := s.cfg.AllProfiles[pn]
	if !ok {
		fail(w, http.StatusBadRequest, "unknown profile "+pn)
		return
	}
	opts, err := optionsFromQuery(r)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	data, _, err := readUpload(w, r)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	img, err := render.DecodeImage(bytes.NewReader(data))
	if err != nil {
		fail(w, http.StatusUnsupportedMediaType, err.Error())
		return
	}
	g, err := render.FromImage(pr, img, opts)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	f, err := render.Encode(pr, g)
	if err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(f.Preview)
}

func (s *Server) pushImage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	d, ok := s.reg.Get(id)
	if !ok {
		fail(w, http.StatusNotFound, "no such device")
		return
	}
	opts, err := optionsFromQuery(r)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	data, name, err := readUpload(w, r)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := render.DecodeImage(bytes.NewReader(data)); err != nil {
		fail(w, http.StatusUnsupportedMediaType, err.Error())
		return
	}
	now := s.now()
	p := &pushed{Name: name, Opts: opts, At: now, original: data}
	if p.Name == "" {
		p.Name = "pushed image"
	}
	if v := r.URL.Query().Get("seconds"); v != "" && v != "0" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 30*86400 {
			fail(w, http.StatusBadRequest, "seconds must be 1..2592000, or omitted to keep it until cleared")
			return
		}
		p.Until = now.Add(time.Duration(n) * time.Second)
	}
	// Encode now so a bad image is reported to the caller, not discovered on a sleeping device.
	if _, err := s.push.frameFor(p, s.cfg.AllProfiles[d.Profile]); err != nil {
		fail(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err := s.push.set(id, p); err != nil {
		s.log.Warn("could not persist pushed image; it will not survive a restart", "device", id, "err", err)
	}
	s.log.Info("image pushed", "device", id, "name", p.Name, "bytes", len(data))
	writeJSON(w, http.StatusOK, map[string]any{"status": 200, "pushed": p.info()})
}

func (s *Server) clearImage(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.reg.Get(r.PathValue("id")); !ok {
		fail(w, http.StatusNotFound, "no such device")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": 200, "was_pushed": s.push.clear(r.PathValue("id"))})
}
