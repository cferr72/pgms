package cmd

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// A terminated session is watched until its process exits — a new session on
// its pid is not it — and for no longer than killWait.
func TestWaitEnded(t *testing.T) {
	start := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	row := func(backendStart time.Time) []any {
		return []any{int32(10), int32(0), uint32(1), "app", uint32(20), "app", "api", "", "", int32(-1),
			backendStart, nil, nil, nil, "", "", "idle", int64(0), int64(0), int64(0), "", clientBackend,
			false, false, nil, start}
	}
	for _, c := range []struct {
		name  string
		gone  time.Duration // when the process exits; 0 never
		reuse bool          // another session takes the pid then
		ended bool
		took  time.Duration
	}{
		{"exits at once", time.Nanosecond, false, true, killPoll},
		{"exits later", 2 * time.Second, false, true, 2 * time.Second},
		{"pid reused", 2 * time.Second, true, true, 2 * time.Second},
		{"stays", 0, false, false, killWait},
	} {
		synctest.Test(t, func(t *testing.T) {
			t0 := time.Now()
			f := pgmotest.New(t)
			f.On("a.pid = $1", func(pgmotest.Query) pgmotest.Result {
				switch {
				case c.gone == 0 || time.Since(t0) < c.gone:
					return pgmotest.Result{Rows: [][]any{row(start)}}
				case c.reuse:
					return pgmotest.Result{Rows: [][]any{row(start.Add(time.Hour))}}
				}
				return pgmotest.Result{}
			})
			ended, err := waitEnded(t.Context(), f.Server(), &pgmo.Session{PID: 10, RoleOID: 20, DatabaseOID: 1, BackendStart: start})
			if err != nil || ended != c.ended || time.Since(t0) != c.took {
				t.Errorf("%s: ended %v after %v, %v; want %v after %v", c.name, ended, time.Since(t0), err, c.ended, c.took)
			}
		})
	}
}
