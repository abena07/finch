package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClaude(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "made-up")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "made-up")
	status, stop := 200, "end_turn"
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != "/gw/v1/messages" || r.Header.Get("X-Api-Key") != "" || r.Header.Get("Authorization") != "" {
			t.Errorf("%s %v", r.URL.Path, r.Header)
		}
		if !strings.Contains(string(body), `"effort":"low"`) || strings.Contains(string(body), `"tools"`) {
			t.Errorf("body %s", body)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status != 200 {
			fmt.Fprint(w, `{"type":"error","error":{"type":"x","message":"y"}}`)
			return
		}
		fmt.Fprintf(w, `{"id":"m","type":"message","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"thinking","thinking":"","signature":"s"},{"type":"text","text":"hi"}],"stop_reason":%q,"usage":{"input_tokens":7,"output_tokens":3}}`, stop)
	}))
	defer srv.Close()
	c := newClaude(srv.URL+"/gw/", "claude-haiku-5-5")
	req := Request{System: "s", Prompt: "p", MaxTokens: 100}

	res, err := c.Complete(context.Background(), req)
	if err != nil || res.Text != "hi" || res.InTokens != 7 || res.OutTokens != 3 {
		t.Fatalf("%+v %v", res, err)
	}
	for _, s := range []string{"refusal", "max_tokens"} {
		stop = s
		res, err := c.Complete(context.Background(), req)
		var e *Error
		if !errors.As(err, &e) || !e.Permanent || !e.Billed || res.OutTokens != 3 {
			t.Errorf("%s: %+v %v", s, res, err)
		}
	}
	for code, want := range map[int]Error{400: {Permanent: true, Unbilled: true}, 403: {Permanent: true, Unbilled: true}, 429: {Unbilled: true}, 529: {Unbilled: true}, 500: {}} {
		status, calls = code, 0
		_, err := c.Complete(context.Background(), req)
		var e *Error
		if !errors.As(err, &e) || e.Permanent != want.Permanent || e.Unbilled != want.Unbilled || calls != 1 {
			t.Errorf("%d: %+v after %d calls", code, e, calls)
		}
	}
	if _, err := NewClaude("../evil", "m"); err == nil {
		t.Error("bad connection id must be refused")
	}
}
