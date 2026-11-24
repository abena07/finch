package creature

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	sprites "github.com/superfly/sprites-go"
)

// Sprite is a Machine backed by a real Sprite, which must already exist.
type Sprite struct{ s *sprites.Sprite }

func NewSprite(client *sprites.Client, name string) (*Sprite, error) {
	if !strings.HasPrefix(name, "finch-creature-") {
		return nil, fmt.Errorf("%q is not a creature", name)
	}
	return &Sprite{client.Sprite(name)}, nil
}

func (m *Sprite) NetworkDenied(ctx context.Context) (bool, error) {
	p, err := m.s.GetNetworkPolicy(ctx)
	if err != nil {
		return false, err
	}
	// Exactly one rule. An empty list would mean no restrictions at all.
	return len(p.Rules) == 1 && p.Rules[0] == sprites.NetworkPolicyRule{Domain: "*", Action: "deny"}, nil
}

func (m *Sprite) DenyNetwork(ctx context.Context) error {
	return m.s.UpdateNetworkPolicy(ctx, &sprites.NetworkPolicy{Rules: []sprites.NetworkPolicyRule{{Domain: "*", Action: "deny"}}})
}

func (m *Sprite) Checkpoint(ctx context.Context, comment string) (string, error) {
	cs, err := m.s.ListCheckpoints(ctx, "")
	if err != nil {
		return "", err
	}
	for _, c := range cs {
		if c.Comment == comment && !c.IsAuto && c.ID != "Current" {
			return c.ID, nil
		}
	}
	return "", nil
}

func streamError(m *sprites.StreamMessage) error {
	if m.Type == "error" {
		return errors.New(m.Error + m.Data)
	}
	return nil
}

func (m *Sprite) CreateCheckpoint(ctx context.Context, comment string) error {
	st, err := m.s.CreateCheckpointWithComment(ctx, comment)
	if err != nil {
		return err
	}
	return st.ProcessAll(streamError)
}

func (m *Sprite) Restore(ctx context.Context, id string) error {
	st, err := m.s.RestoreCheckpoint(ctx, id)
	if err != nil {
		return err
	}
	return st.ProcessAll(streamError)
}

func (m *Sprite) Exec(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	cmd := m.s.CommandContext(ctx, args[0], args[1:]...)
	cmd.Stdin = bytes.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		msg := errOut.String()
		if len(msg) > 500 {
			msg = msg[len(msg)-500:]
		}
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(msg))
	}
	return out.Bytes(), nil
}
