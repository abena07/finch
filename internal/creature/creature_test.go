package creature

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/abena07/finch/internal/runner"
)

type fake struct {
	denied, denyFails bool
	base              string
	log               []string
	reply             string
	execErr           error
	job               job
}

func (f *fake) NetworkDenied(context.Context) (bool, error) { return f.denied, nil }
func (f *fake) DenyNetwork(context.Context) error {
	f.log = append(f.log, "deny")
	f.denied = !f.denyFails
	return nil
}
func (f *fake) Checkpoint(context.Context, string) (string, error) { return f.base, nil }
func (f *fake) CreateCheckpoint(context.Context, string) error {
	f.log, f.base = append(f.log, "checkpoint"), "v2"
	return nil
}
func (f *fake) Restore(_ context.Context, id string) error {
	f.log = append(f.log, "restore "+id)
	return nil
}
func (f *fake) Exec(_ context.Context, in []byte, args ...string) ([]byte, error) {
	if strings.Contains(strings.Join(args, " "), "find /tmp") {
		f.log = append(f.log, "clean")
		return nil, nil
	}
	f.log = append(f.log, "run")
	if err := json.Unmarshal(in, &f.job); err != nil {
		return nil, err
	}
	return []byte(f.reply), f.execErr
}

const two = `{"results":[{"stdout":"aGk=","stderr":"","failure":""},{"stdout":"","stderr":"eA==","failure":"timeout"}]}`

func TestRunIsCleanEveryTime(t *testing.T) {
	f := &fake{reply: two}
	r := &Runner{Machine: f}
	for range 2 {
		outs, err := r.Run(context.Background(), []byte("code"), []string{"a", "b"})
		if err != nil || string(outs[0].Stdout) != "hi" || outs[1].Failure != runner.Timeout {
			t.Fatalf("%+v %v", outs, err)
		}
	}
	want := []string{"deny", "checkpoint", "restore v2", "clean", "run", "restore v2", "clean", "run"}
	if !reflect.DeepEqual(f.log, want) {
		t.Errorf("got %v", f.log)
	}
	if f.job.Parser != "code" || len(f.job.Texts) != 2 || f.job.Check == "" {
		t.Errorf("job %+v", f.job)
	}
}

func TestResetAheadOfTime(t *testing.T) {
	f := &fake{reply: two, denied: true, base: "v2"}
	r := &Runner{Machine: f}
	run := func() {
		t.Helper()
		if _, err := r.Run(context.Background(), nil, []string{"a", "b"}); err != nil {
			t.Fatal(err)
		}
	}
	run()
	if err := r.Reset(context.Background()); err != nil {
		t.Fatal(err)
	}
	run() // needs no second reset
	run() // not reset since a parser ran
	f.execErr = errors.New("gone")
	_, _ = r.Run(context.Background(), nil, []string{"a", "b"})
	f.execErr = nil
	run() // a failed run leaves it dirty
	if err := r.Reset(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.denied = false // someone opened the network: do not trust the reset
	run()
	want := []string{"restore v2", "clean", "run", "restore v2", "clean", "run", "restore v2", "clean", "run", "restore v2", "clean", "run", "restore v2", "clean", "run", "restore v2", "clean", "deny", "restore v2", "clean", "run"}
	if !reflect.DeepEqual(f.log, want) {
		t.Errorf("got  %v\nwant %v", f.log, want)
	}
}

func TestFailsClosed(t *testing.T) {
	f := &fake{denyFails: true, reply: two}
	if _, err := (&Runner{Machine: f}).Run(context.Background(), nil, []string{"a", "b"}); err == nil || reflect.DeepEqual(f.log[len(f.log)-1], "run") {
		t.Errorf("network open: err %v log %v", err, f.log)
	}
	for name, f := range map[string]*fake{
		"check failed": {denied: true, base: "v2", reply: `{"error":"sandbox check failed"}`},
		"garbage":      {denied: true, base: "v2", reply: "boom"},
		"short":        {denied: true, base: "v2", reply: `{"results":[]}`},
		"exec":         {denied: true, base: "v2", execErr: errors.New("gone")},
	} {
		if _, err := (&Runner{Machine: f}).Run(context.Background(), nil, []string{"a", "b"}); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestOnlyCreaturesCanBeControlled(t *testing.T) {
	if _, err := NewSprite(nil, "finch-nature"); err == nil {
		t.Error("nature must be refused")
	}
}
