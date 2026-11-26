// Package scout opens links from texts in a throwaway browser on the scout
// sprite, which has internet but no secrets, and restores it after each visit.
package scout

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"
)

//go:embed visit.py
var visitPy []byte

// Python is the interpreter on the scout that has the browser installed.
const Python = "/.sprite/languages/python/pyenv/versions/3.13.17/bin/python3"

const baseline = "finch-scout-baseline"

// Visit is what the page did. Screenshot is a base64 jpeg.
type Visit struct {
	URL        string   `json:"url"`
	FinalURL   string   `json:"final_url"`
	Hops       []string `json:"hops"`
	Status     int      `json:"status"`
	Title      string   `json:"title"`
	Text       string   `json:"text"`
	AsksFor    []string `json:"asks_for"`
	Download   string   `json:"download"`
	Error      string   `json:"error"`
	Screenshot string   `json:"screenshot"`
}

// Machine is the part of a sprite the scout needs.
type Machine interface {
	Exec(ctx context.Context, stdin []byte, args ...string) ([]byte, error)
	Checkpoint(ctx context.Context, comment string) (string, error)
	CreateCheckpoint(ctx context.Context, comment string) error
	Restore(ctx context.Context, id string) error
}

type Scout struct {
	M    Machine
	mu   sync.Mutex
	base string
}

// Visit opens one link. Only one visit runs at a time, and the sprite is put
// back to its clean checkpoint afterwards, so nothing a page leaves behind lasts.
func (s *Scout) Visit(ctx context.Context, url string) (*Visit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.base == "" {
		id, err := s.M.Checkpoint(ctx, baseline)
		if err == nil && id == "" {
			if err = s.M.CreateCheckpoint(ctx, baseline); err == nil {
				id, err = s.M.Checkpoint(ctx, baseline)
			}
		}
		if err != nil || id == "" {
			return nil, errors.Join(errors.New("scout baseline not found"), err)
		}
		s.base = id
	}
	defer func() {
		rctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		if err := s.M.Restore(rctx, s.base); err != nil {
			log.Print("scout: restore: ", err)
		}
	}()
	vctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	out, err := s.M.Exec(vctx, visitPy, Python, "-", url)
	if err != nil {
		return nil, err
	}
	out = bytes.TrimSpace(out)
	if i := bytes.LastIndexByte(out, '\n'); i >= 0 {
		out = out[i+1:]
	}
	var v Visit
	if err := json.Unmarshal(out, &v); err != nil {
		return nil, fmt.Errorf("scout reply: %w", err)
	}
	if len(v.Screenshot) > 2<<20 {
		v.Screenshot = ""
	}
	return &v, nil
}
