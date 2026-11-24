//go:build unix

package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Local runs parsers on this machine. It limits time and output but is NOT a
// sandbox: use it only for code you trust, never for LLM-written parsers.
type Local struct {
	Python  string        // default "python3"
	Timeout time.Duration // per text, default 5s
}

func (l Local) Run(ctx context.Context, parser []byte, texts []string) ([]Output, error) {
	python, timeout := l.Python, l.Timeout
	if python == "" {
		python = "python3"
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	dir, err := os.MkdirTemp("", "finch-creature-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "parser.py")
	if err := os.WriteFile(path, parser, 0o600); err != nil {
		return nil, err
	}

	outs := make([]Output, 0, len(texts))
	for _, text := range texts {
		out, err := runOne(ctx, python, path, dir, text, timeout)
		if err != nil {
			return nil, err
		}
		outs = append(outs, out)
	}
	return outs, nil
}

func runOne(parent context.Context, python, path, dir, text string, timeout time.Duration) (Output, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, python, "-I", "-X", "utf8", path)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")} // no secrets from our environment
	cmd.Stdin = strings.NewReader(text)
	var stdout, stderr capped
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// Own process group, so children of a hung parser die too.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second

	if err := cmd.Start(); err != nil {
		return Output{}, fmt.Errorf("start %s: %w", python, err)
	}
	err := cmd.Wait()
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // leftover children

	if parent.Err() != nil {
		return Output{}, parent.Err()
	}
	out := Output{Stdout: stdout.buf.Bytes(), Stderr: stderr.buf.Bytes()}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded) && err != nil:
		out.Failure = Timeout
	case err != nil:
		out.Failure = Crash
	case stdout.over:
		out.Failure = TooBig
	}
	return out, nil
}

// capped keeps the first MaxOutput bytes and drops the rest.
type capped struct {
	buf  bytes.Buffer
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	keep := p
	if room := MaxOutput - c.buf.Len(); len(keep) > room {
		keep, c.over = keep[:room], true
	}
	c.buf.Write(keep)
	return len(p), nil
}
