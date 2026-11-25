package awake

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestHoldRenewsAndReleases(t *testing.T) {
	dir, err := os.MkdirTemp("", "aw") // unix socket paths must be short
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "s")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	got := map[string]int{}
	last := ""
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		last = r.Method
		got[r.Method+" "+r.URL.Path]++
	})}
	go srv.Serve(l)
	defer srv.Close()

	release, err := hold(context.Background(), path, 10*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	release()
	mu.Lock()
	defer mu.Unlock()
	if got["PUT /v1/tasks/finch"] < 2 || got["DELETE /v1/tasks/finch"] != 1 || last != "DELETE" {
		t.Errorf("%v, last %s", got, last)
	}
}
