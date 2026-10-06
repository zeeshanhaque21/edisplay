package api

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const maxFirmwareBytes = 4 << 20

var (
	boardRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,23}$`)
	versionRe = regexp.MustCompile(`^(\d{1,4})\.(\d{1,4})\.(\d{1,4})$`)
)

// version is a parsed major.minor.patch.
type version [3]int

func parseVersion(s string) (version, bool) {
	m := versionRe.FindStringSubmatch(strings.TrimPrefix(strings.TrimSpace(s), "v"))
	if m == nil {
		return version{}, false
	}
	var v version
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, true
}

func (v version) newerThan(o version) bool {
	for i := range v {
		if v[i] != o[i] {
			return v[i] > o[i]
		}
	}
	return false
}

func (v version) String() string { return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]) }

// firmwareStore holds OTA images as <dir>/<board>/<version>.bin.
type firmwareStore struct {
	mu  sync.Mutex
	dir string
}

type firmwareImage struct {
	Board   string `json:"board"`
	Version string `json:"version"`
	Bytes   int64  `json:"bytes"`
	MD5     string `json:"md5"`
}

func (f *firmwareStore) path(board, ver string) string {
	return filepath.Join(f.dir, board, ver+".bin")
}

func (f *firmwareStore) list() []firmwareImage {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []firmwareImage
	boards, _ := os.ReadDir(f.dir)
	for _, b := range boards {
		files, _ := os.ReadDir(filepath.Join(f.dir, b.Name()))
		for _, e := range files {
			ver, ok := strings.CutSuffix(e.Name(), ".bin")
			if _, valid := parseVersion(ver); !ok || !valid || !boardRe.MatchString(b.Name()) {
				continue
			}
			data, err := os.ReadFile(f.path(b.Name(), ver))
			if err != nil {
				continue
			}
			sum := md5.Sum(data)
			out = append(out, firmwareImage{b.Name(), ver, int64(len(data)), hex.EncodeToString(sum[:])})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Board != out[j].Board {
			return out[i].Board < out[j].Board
		}
		a, _ := parseVersion(out[i].Version)
		b, _ := parseVersion(out[j].Version)
		return a.newerThan(b) // newest first, so latest() is the first match
	})
	return out
}

// latest returns the newest image for a board.
func (f *firmwareStore) latest(board string) (firmwareImage, bool) {
	for _, img := range f.list() {
		if img.Board == board {
			return img, true // list is newest first within a board
		}
	}
	return firmwareImage{}, false
}

// offer decides whether a device should update. It never downgrades and never offers to a device that
// did not say which board it is or what it runs.
func (f *firmwareStore) offer(board, running string) (firmwareImage, bool) {
	cur, ok := parseVersion(running)
	if !ok || !boardRe.MatchString(board) {
		return firmwareImage{}, false
	}
	img, ok := f.latest(board)
	if !ok {
		return firmwareImage{}, false
	}
	if latest, _ := parseVersion(img.Version); !latest.newerThan(cur) {
		return firmwareImage{}, false
	}
	return img, true
}

func (s *Server) listFirmware(w http.ResponseWriter, _ *http.Request) {
	imgs := s.fw.list()
	if imgs == nil {
		imgs = []firmwareImage{}
	}
	writeJSON(w, http.StatusOK, imgs)
}

func (s *Server) uploadFirmware(w http.ResponseWriter, r *http.Request) {
	board, ver := r.PathValue("board"), r.PathValue("version")
	if _, ok := parseVersion(ver); !ok || !boardRe.MatchString(board) {
		fail(w, http.StatusBadRequest, "board must be lowercase letters, digits, - or _; version must look like 1.2.3")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxFirmwareBytes))
	if err != nil {
		fail(w, http.StatusRequestEntityTooLarge, "firmware is larger than 4 MB")
		return
	}
	// ESP8266 and ESP32 application images both begin with the magic byte 0xE9.
	if len(data) < 1024 || data[0] != 0xE9 {
		fail(w, http.StatusUnprocessableEntity, "not an ESP firmware image (it must be the application .bin, which starts with 0xE9)")
		return
	}
	s.fw.mu.Lock()
	defer s.fw.mu.Unlock()
	p := s.fw.path(board, ver)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.Rename(tmp, p); err != nil {
		fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	sum := md5.Sum(data)
	s.log.Info("firmware uploaded", "board", board, "version", ver, "bytes", len(data))
	writeJSON(w, http.StatusOK, firmwareImage{board, ver, int64(len(data)), hex.EncodeToString(sum[:])})
}

func (s *Server) deleteFirmware(w http.ResponseWriter, r *http.Request) {
	board, ver := r.PathValue("board"), r.PathValue("version")
	if _, ok := parseVersion(ver); !ok || !boardRe.MatchString(board) {
		fail(w, http.StatusBadRequest, "bad board or version")
		return
	}
	s.fw.mu.Lock()
	defer s.fw.mu.Unlock()
	if err := os.Remove(s.fw.path(board, ver)); err != nil {
		fail(w, http.StatusNotFound, "no such firmware")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": 200})
}

// serveFirmware is public (the firmware downloads it without credentials). It sets x-MD5, which both
// the ESP8266 and ESP32 updaters verify before they commit the new image.
func (s *Server) serveFirmware(w http.ResponseWriter, r *http.Request) {
	board := r.PathValue("board")
	ver, ok := strings.CutSuffix(r.PathValue("file"), ".bin")
	if _, valid := parseVersion(ver); !ok || !valid || !boardRe.MatchString(board) {
		http.NotFound(w, r)
		return
	}
	s.fw.mu.Lock()
	data, err := os.ReadFile(s.fw.path(board, ver))
	s.fw.mu.Unlock()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	sum := md5.Sum(data)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("x-MD5", hex.EncodeToString(sum[:]))
	_, _ = w.Write(data)
}
