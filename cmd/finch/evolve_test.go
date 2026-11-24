package main

import "testing"

func TestClaudeNeverRunsLocally(t *testing.T) {
	full := map[string]string{"SPRITES_TOKEN": "made-up", "ANTHROPIC_CONNECTION_ID": "conn"}
	for _, c := range []struct {
		model, creature string
		env             map[string]string
		ok              bool
	}{
		{"fake", "", nil, true},
		{"fake", "finch-creature-1", full, true},
		{"claude", "finch-creature-1", full, true},
		{"claude", "", full, false},
		{"claude", "finch-nature", full, false},
		{"claude", "finch-creature-1", nil, false},
		{"claude", "finch-creature-1", map[string]string{"ANTHROPIC_CONNECTION_ID": "conn"}, false},
		{"other", "finch-creature-1", full, false},
	} {
		_, _, err := pick(c.model, c.creature, func(k string) string { return c.env[k] })
		if (err == nil) != c.ok {
			t.Errorf("%s %q: %v", c.model, c.creature, err)
		}
	}
}
