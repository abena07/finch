package notify

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Button actions a notification can carry.
const (
	Fine   = "fine"   // that's fine: noted, nothing changes
	Cancel = "cancel" // i cancelled this: mark the subscription cancelled
)

// TicketLife is how long a button keeps working.
const TicketLife = 7 * 24 * time.Hour

// Ticket is what a button may do: one action on one notification.
type Ticket struct {
	N int64  `json:"n"`           // notification
	A string `json:"a"`           // action
	K string `json:"k,omitempty"` // subscription key, for cancel
	X int64  `json:"x"`           // expiry, unix seconds
}

// Signer makes and checks tickets, so only buttons finch sent can act.
type Signer struct{ key []byte }

// NewSigner derives the signing key from a secret, such as finch's token.
func NewSigner(secret string) *Signer {
	k := sha256.Sum256([]byte("finch notification buttons\x00" + secret))
	return &Signer{key: k[:]}
}

func (s *Signer) mac(b []byte) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write(b)
	return m.Sum(nil)
}

func (s *Signer) Make(t Ticket) string {
	b, _ := json.Marshal(t)
	e := base64.RawURLEncoding
	return e.EncodeToString(b) + "." + e.EncodeToString(s.mac(b))
}

var ErrTicket = errors.New("this button is not valid or has expired")

func (s *Signer) Read(token string, now time.Time) (Ticket, error) {
	var t Ticket
	body, sig, ok := strings.Cut(token, ".")
	e := base64.RawURLEncoding
	b, err1 := e.DecodeString(body)
	got, err2 := e.DecodeString(sig)
	if !ok || err1 != nil || err2 != nil || !hmac.Equal(got, s.mac(b)) || json.Unmarshal(b, &t) != nil {
		return t, ErrTicket
	}
	if now.Unix() > t.X || (t.A != Fine && t.A != Cancel) || t.A == Cancel && t.K == "" {
		return t, ErrTicket
	}
	return t, nil
}
