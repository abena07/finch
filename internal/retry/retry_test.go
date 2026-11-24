package retry

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestDo(t *testing.T) {
	boom := errors.New("boom")
	for _, c := range []struct {
		name  string
		fail  int // failures before success
		perm  bool
		calls int
		err   error
	}{
		{"first try", 0, false, 1, nil},
		{"recovers", 2, false, 3, nil},
		{"gives up", 9, false, 3, boom},
		{"permanent", 9, true, 1, boom},
	} {
		calls := 0
		err := Do(context.Background(), Policy{Attempts: 3, Base: time.Millisecond}, func(int) error {
			if calls++; calls <= c.fail {
				if c.perm {
					return Permanent(boom)
				}
				return boom
			}
			return nil
		})
		if calls != c.calls || !errors.Is(err, c.err) {
			t.Errorf("%s: %d calls, err %v", c.name, calls, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	err := Do(ctx, Policy{Attempts: 5, Base: time.Hour}, func(int) error { cancel(); return boom })
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancel: %v", err)
	}
}
