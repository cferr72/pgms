package cli

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/cli/spec"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
)

func TestProfileList(t *testing.T) {
	h := newQueryHarness(t)
	h.cfg.Connections = append(h.cfg.Connections, config.Connection{Name: "b", Service: "pg18"})
	r := h.run(t, "", "profile", "list", "--all", "-o", "json")
	if r.exit != 0 {
		t.Fatalf("exit %d\n%s", r.exit, r.stdout)
	}
	rows := envelope(t, r.stdout)["resultSets"].([]any)[0].(map[string]any)["rows"].([]any)
	if len(rows) != 2 {
		t.Fatalf("rows %v", rows)
	}
	dev, recent := rows[0].([]any), rows[1].([]any)
	if dev[0] != "dev" || dev[1] != "profile" || dev[2] != "db1" || dev[3] != float64(5433) || dev[7] != "write" || dev[8] != "none" {
		t.Errorf("dev %v", dev)
	}
	if recent[1] != "recent" || recent[6] != "pg18" || recent[2] != nil || recent[7] != nil {
		t.Errorf("recent %v", recent)
	}
}

func TestProfileListEmptySaysHowToMakeOne(t *testing.T) {
	h := newQueryHarness(t)
	h.cfg.Connections = nil
	if r := h.run(t, "", "profile", "list"); r.exit != 0 || !strings.Contains(r.stdout, "No saved connections.") {
		t.Errorf("exit %d\n%s", r.exit, r.stdout)
	}
}

func TestProfileShowNeverPrintsSecrets(t *testing.T) {
	h := newQueryHarness(t)
	h.cfg.Connections[0].Password = "s3cret"
	h.cfg.Connections[0].ExtraProperties = "options=-csearch_path=s3cret2 application_name=x"
	r := h.run(t, "", "profile", "show", "DEV")
	if r.exit != 0 || !strings.Contains(r.stdout, "PASSWORD: saved") || !strings.Contains(r.stdout, "MAX_ALLOW: write") ||
		strings.Contains(r.stdout, "s3cret") {
		t.Errorf("exit %d\n%s", r.exit, r.stdout)
	}
}

func TestProfileNotFound(t *testing.T) {
	h := newQueryHarness(t)
	for _, argv := range [][]string{{"profile", "show", "dve"}, {"profile", "test", "dve"}, {"query", "run", "-p", "dve", "-Q", "SELECT 1"}} {
		r := h.run(t, "", argv...)
		if r.exit != 8 || !strings.Contains(r.stdout, "Did you mean dev?") {
			t.Errorf("%q: exit %d\n%s", argv, r.exit, r.stdout)
		}
	}
}

func TestProfileTestMapsConnectFailures(t *testing.T) {
	h := newQueryHarness(t)
	d := h.deps(t)
	d.Connect = func(ctx context.Context, _ config.Connection, _ db.Role) (*db.ServerConn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	r := runTreeEnv(t, newCommandTree(d), "profile", "test", "dev", "--connect-timeout", "1")
	if r.exit != 6 || !strings.Contains(r.stdout, "Raise --connect-timeout (now 1 s, at most 30)") {
		t.Errorf("exit %d\n%s", r.exit, r.stdout)
	}
	d.Connect = func(context.Context, config.Connection, db.Role) (*db.ServerConn, error) {
		return nil, errors.New("refused")
	}
	if r := runTreeEnv(t, newCommandTree(d), "profile", "test", "dev", "--connect-timeout", "0"); r.exit != 2 {
		t.Errorf("--connect-timeout 0: exit %d", r.exit)
	}
}

// runTreeEnv is runTree with a background context.
func runTreeEnv(t *testing.T, tree *spec.Tree, argv ...string) runResult {
	t.Helper()
	return runTree(t, context.Background(), tree, argv...)
}
