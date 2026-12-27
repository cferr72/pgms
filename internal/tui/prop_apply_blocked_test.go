package tui

import (
	"testing"
	"time"

	"github.com/radix29/pgmo"
)

// blockedLabel names the blocker of the run's own wait, skipping a longer wait
// of another of the connection's backends that began before the run did.
func TestBlockedLabel(t *testing.T) {
	older := pgmo.BlockedBackend{PID: 70, WaitTime: 5 * time.Minute, BlockerPID: 80, BlockerRole: "bob"}
	apply := pgmo.BlockedBackend{PID: 61, WaitTime: 12400 * time.Millisecond, BlockerPID: 57,
		BlockerRole: "alice", BlockerClient: "10.0.0.7", BlockerApplication: "psql"}
	for _, tc := range []struct {
		name    string
		blocked []pgmo.BlockedBackend
		want    string
	}{
		{"none", nil, "Applying..."},
		{"only an older wait", []pgmo.BlockedBackend{older}, "Applying..."},
		{"the run's wait under an older one", []pgmo.BlockedBackend{older, apply}, "Blocked 12s by session 57 (alice@10.0.0.7, psql)"},
		{"over a Unix socket", []pgmo.BlockedBackend{{WaitTime: 3 * time.Second, BlockerPID: 9, BlockerRole: "bob"}}, "Blocked 3s by session 9 (bob)"},
		{"blocker with no role", []pgmo.BlockedBackend{{WaitTime: 3 * time.Second, BlockerPID: 9, BlockerApplication: "agent"}},
			"Blocked 3s by session 9 (agent)"},
		{"blocker that has ended", []pgmo.BlockedBackend{{WaitTime: 3 * time.Second, BlockerPID: 9}}, "Blocked 3s by session 9"},
		{"prepared transaction", []pgmo.BlockedBackend{{WaitTime: 3 * time.Second}}, "Blocked 3s by a prepared transaction"},
	} {
		if got := blockedLabel("Applying...", tc.blocked, 13*time.Second); got != tc.want {
			t.Errorf("%s: blockedLabel = %q, want %q", tc.name, got, tc.want)
		}
	}
}
