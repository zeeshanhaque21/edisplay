// Package pictures stores the photos shown in the Scribe dashboard's picture box.
//
// Every upload is converted once, at upload time, to the box's exact size in the
// panel's 16 gray levels, so the device downloads a small PNG and draws it as is.
// One picture is shown per local day, rotating through the collection.
package pictures

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"edisplay/internal/render"
)

// The picture box on the dashboard, in Scribe pixels.
const (
	BoxW = 620
	BoxH = 210
	// MaxPictures bounds the collection.
	MaxPictures = 60
)

var (
	// ErrNotFound means no picture has that id.
	ErrNotFound = errors.New("picture not found")
	// ErrFull means the collection is at MaxPictures.
	ErrFull = fmt.Errorf("the collection is full (%d pictures); remove one first", MaxPictures)
	idRe    = regexp.MustCompile(`^[0-9a-f]{16}$`)
)

// Item is one stored picture.
type Item struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	Fit   string    `json:"fit"`
	Added time.Time `json:"added"`
}

// Store is a directory of processed pictures plus an index.
type Store struct {
	mu    sync.Mutex
	dir   string
	items []Item
}

// Open loads (or creates) the collection under dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{dir: dir}
	b, err := os.ReadFile(filepath.Join(dir, "index.json"))
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(b, &s.items); err != nil {
			return nil, fmt.Errorf("pictures index: %w", err)
		}
	}
	return s, nil
}

func (s *Store) path(id string) string { return filepath.Join(s.dir, id+".png") }

// saveIndexLocked writes the index atomically.
func (s *Store) saveIndexLocked() error {
	b, err := json.MarshalIndent(s.items, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(s.dir, "index.json.tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(s.dir, "index.json"))
}

// CleanName reduces an uploaded file name to something safe to show.
func CleanName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, name)
	if r := []rune(name); len(r) > 80 {
		name = string(r[:80])
	}
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "picture"
	}
	return name
}

// Process converts any supported image to the box size in 16 gray levels.
// fit is "cover" (fill the box, cropping) or "contain" (whole picture, white bars).
func Process(data []byte, fit string) ([]byte, error) {
	if fit != "cover" && fit != "contain" {
		return nil, fmt.Errorf("fit must be cover or contain")
	}
	img, err := render.DecodeImage(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	g, err := render.FromImage(render.Profile{Width: BoxW, Height: BoxH, Levels: 16}, img, render.ImageOptions{Fit: fit})
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := png.Encode(&out, g); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Add converts and stores one picture.
func (s *Store) Add(name string, data []byte, fit string) (Item, error) {
	if len(data) == 0 {
		return Item{}, errors.New("empty upload")
	}
	processed, err := Process(data, fit)
	if err != nil {
		return Item{}, err
	}
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return Item{}, err
	}
	item := Item{ID: hex.EncodeToString(raw[:]), Name: CleanName(name), Fit: fit, Added: time.Now().UTC().Truncate(time.Second)}

	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.items) >= MaxPictures {
		return Item{}, ErrFull
	}
	if err := os.WriteFile(s.path(item.ID), processed, 0o644); err != nil {
		return Item{}, err
	}
	s.items = append(s.items, item)
	if err := s.saveIndexLocked(); err != nil {
		s.items = s.items[:len(s.items)-1]
		_ = os.Remove(s.path(item.ID))
		return Item{}, err
	}
	return item, nil
}

// List returns the pictures, oldest first.
func (s *Store) List() []Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Item{}, s.items...)
}

// Remove deletes one picture.
func (s *Store) Remove(id string) error {
	if !idRe.MatchString(id) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, it := range s.items {
		if it.ID != id {
			continue
		}
		prev := append([]Item(nil), s.items...)
		s.items = append(s.items[:i], s.items[i+1:]...)
		if err := s.saveIndexLocked(); err != nil {
			s.items = prev
			return err
		}
		_ = os.Remove(s.path(id))
		return nil
	}
	return ErrNotFound
}

// PNG returns the processed picture.
func (s *Store) PNG(id string) ([]byte, error) {
	if !idRe.MatchString(id) {
		return nil, ErrNotFound
	}
	s.mu.Lock()
	known := false
	for _, it := range s.items {
		known = known || it.ID == id
	}
	s.mu.Unlock()
	if !known {
		return nil, ErrNotFound
	}
	b, err := os.ReadFile(s.path(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return b, err
}

// Pick chooses the picture for a local day: the collection rotates once a day.
func (s *Store) Pick(day time.Time) (Item, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.items) == 0 {
		return Item{}, false
	}
	days := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400
	return s.items[int(days%int64(len(s.items)))], true
}
