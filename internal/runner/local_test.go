//go:build unix

package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func run1(t *testing.T, l Local, src, text string) Output {
	t.Helper()
	outs, err := l.Run(context.Background(), []byte(src), []string{text})
	if err != nil {
		t.Fatal(err)
	}
	return outs[0]
}

func TestUnicodeRoundTrip(t *testing.T) {
	o := run1(t, Local{}, "import sys; print(sys.stdin.read())", "£5 ₦9")
	if o.Failure != OK || strings.TrimSpace(string(o.Stdout)) != "£5 ₦9" {
		t.Fatalf("%+v %q", o, o.Stdout)
	}
}

func TestCrashDoesNotStopTheRun(t *testing.T) {
	src := "import sys\nif sys.stdin.read()=='bad': raise SystemExit(3)\nprint('ok')"
	outs, err := Local{}.Run(context.Background(), []byte(src), []string{"bad", "good"})
	if err != nil || outs[0].Failure != Crash || outs[1].Failure != OK {
		t.Fatalf("%+v %v", outs, err)
	}
}

func TestTimeoutKillsChildren(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	src := "import subprocess,time\np=subprocess.Popen(['sleep','60'])\nopen(" + strconv.Quote(pidFile) + ",'w').write(str(p.pid))\ntime.sleep(60)"
	start := time.Now()
	o := run1(t, Local{Timeout: 2 * time.Second}, src, "")
	if o.Failure != Timeout || time.Since(start) > 10*time.Second {
		t.Fatalf("%v after %v", o.Failure, time.Since(start))
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(string(data))
	for i := 0; i < 50; i++ {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("child still alive")
}

func TestOutputCap(t *testing.T) {
	o := run1(t, Local{}, "print('x'*1000000)", "")
	if o.Failure != TooBig || len(o.Stdout) != MaxOutput {
		t.Fatalf("%v %d", o.Failure, len(o.Stdout))
	}
}

func TestSecretsNotInherited(t *testing.T) {
	t.Setenv("SPRITES_TOKEN", "made-up")
	o := run1(t, Local{}, "import os; print(os.environ.get('SPRITES_TOKEN'))", "")
	if strings.TrimSpace(string(o.Stdout)) != "None" {
		t.Fatalf("leaked: %s", o.Stdout)
	}
}

func TestInfrastructureProblemsAreErrors(t *testing.T) {
	if _, err := (Local{Python: "no-such-python"}).Run(context.Background(), nil, []string{"x"}); err == nil {
		t.Error("missing python: want error")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (Local{}).Run(ctx, nil, []string{"x"}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: got %v", err)
	}
}
