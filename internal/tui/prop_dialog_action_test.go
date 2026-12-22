package tui

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/radix29/pgmo"
	"github.com/radix29/tuikit/propsheet"
)

// Ported from gossms e1cd025 (prop_dialog_action_test.go).

func TestAsyncStatusButtonPresentationAndRetry(t *testing.T) {
	for _, actionErr := range []error{nil, errors.New("write refused")} {
		name := "success"
		if actionErr != nil {
			name = "error"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := &App{}
				d := &PropDialog{app: a, ctx: t.Context()}
				status := propsheet.Static("Last action", "Ready")
				started := make(chan struct{}, 2)
				release := make(chan struct{})
				button := d.asyncStatusButton("Update", status, "Updating...", func(context.Context, func(string)) (string, error) {
					started <- struct{}{}
					<-release
					return "Updated", actionErr
				})
				button.OnClick()
				<-started
				if status.Value() != "Updating..." {
					t.Fatalf("initial status=%q", status.Value())
				}
				status.SetValue("Progress")
				button.OnClick()
				synctest.Wait()
				select {
				case <-started:
					t.Fatal("busy button launched a second operation")
				default:
				}
				if status.Value() != "Progress" {
					t.Fatalf("duplicate press reset status to %q", status.Value())
				}
				close(release)
				synctest.Wait()
				a.drainPending()
				want := "Updated"
				if actionErr != nil {
					want = "Error: write refused"
				}
				if status.Value() != want {
					t.Fatalf("completion=%q, want %q", status.Value(), want)
				}
				button.OnClick()
				<-started
				synctest.Wait()
				a.drainPending()
				if status.Value() != want {
					t.Fatalf("retry completion=%q, want %q", status.Value(), want)
				}
			})
		})
	}
}

func TestAsyncStatusButtonRetiresFeedbackButKeepsWriteInvalidation(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cancelled bool
		scripted  bool
		err       error
		writes    int
	}{
		{name: "success", writes: 1},
		{name: "failure", err: errors.New("refused")},
		{name: "uncertain cancellation", cancelled: true, err: context.Canceled, writes: 1},
		{name: "script", scripted: true},
		{name: "cancelled script", cancelled: true, scripted: true, err: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := &App{}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.scripted {
					ctx, _ = pgmo.WithScript(ctx)
				}
				d := &PropDialog{app: a, ctx: ctx}
				status := propsheet.Static("Last action", "Ready")
				release := make(chan struct{})
				writes := 0
				button := d.asyncStatusButton("Update", status, "Updating...", func(context.Context, func(string)) (string, error) {
					<-release
					return "Updated", tc.err
				}, func() { writes++ })
				button.OnClick()
				d.ctx = context.Background()
				if tc.cancelled {
					cancel()
				}
				close(release)
				synctest.Wait()
				a.drainPending()
				if writes != tc.writes || status.Value() != "Updating..." {
					t.Fatalf("retired showing: invalidations=%d status=%q, want %d and untouched busy text",
						writes, status.Value(), tc.writes)
				}
			})
		})
	}
}

func TestAsyncStatusButtonCanRetryAfterPanic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := newTestApp()
		d := &PropDialog{app: a, ctx: t.Context()}
		status := propsheet.Static("Last action", "Ready")
		attempts := 0
		button := d.asyncStatusButton("Update", status, "Updating...", func(context.Context, func(string)) (string, error) {
			attempts++
			if attempts == 1 {
				panic("first attempt")
			}
			return "Recovered", nil
		})
		button.OnClick()
		synctest.Wait()
		a.drainPending()
		if status.Value() != "Updating..." {
			t.Fatalf("panic changed existing busy-text policy: %q", status.Value())
		}
		button.OnClick()
		synctest.Wait()
		a.drainPending()
		if status.Value() != "Recovered" {
			t.Fatalf("retry after panic left status=%q", status.Value())
		}
	})
}

// A progress report replaces the busy text while its showing lasts, and says
// nothing once the action is done or another object is shown.
func TestAsyncStatusButtonReportsProgressOnlyWhileShown(t *testing.T) {
	for _, retired := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			a := &App{}
			d := &PropDialog{app: a, ctx: t.Context()}
			status := propsheet.Static("Last action", "")
			release := make(chan struct{})
			var late func(string)
			button := d.asyncStatusButton("Reindex", status, "Reindexing...", func(_ context.Context, report func(string)) (string, error) {
				<-release
				report("half way")
				late = report
				<-release
				return "Done", nil
			})
			button.OnClick()
			want, wantDone := "half way", "Done"
			if retired {
				d.ctx = context.Background()
				want, wantDone = "Reindexing...", "Reindexing..."
			}
			release <- struct{}{}
			synctest.Wait()
			a.drainPending()
			if status.Value() != want {
				t.Errorf("retired %v: progress shows %q, want %q", retired, status.Value(), want)
			}
			close(release)
			synctest.Wait()
			a.drainPending()
			late("too late")
			a.drainPending()
			if status.Value() != wantDone {
				t.Errorf("retired %v: finished shows %q, want %q", retired, status.Value(), wantDone)
			}
		})
	}
}
