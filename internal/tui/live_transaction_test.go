//go:build livedb

package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/query"
)

// Query > Commit and Rollback Transaction end the transaction and keep the
// session, and a COMMIT the server refuses is reported with nothing left open.
// It writes temporary tables only. Run as TestLiveUsedBy.
func TestLiveTransactionMenu(t *testing.T) {
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	o, err := pgmo.ParseConnectionString(*livedb)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	sc, err := db.Connect(ctx, config.Connection{
		Host: o.Host, Port: o.Port, Database: o.Database, User: o.User,
		Service: o.Service, SSLMode: o.SSLMode, SSLRootCert: o.SSLRootCert,
	}, db.RoleExplorer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sc.Close)
	a, qp := newQueryApp(t)
	sess, st, err := query.Open(ctx, sc.Server, sc.Server.CurrentDatabase())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sess.Close)
	qp.conn, qp.session, qp.pid, qp.tx = sc, sess, st.PID, st.Tx

	idle := func() bool { return !qp.executing }
	run := func(sql string, want query.TxStatus) {
		t.Helper()
		qp.editor.SetText(sql)
		qp.Execute()
		drainUntil(t, a, idle, sql)
		if qp.tx != want {
			t.Fatalf("%s: %v, want %v (%s)", sql, qp.tx, want, a.statusText)
		}
	}
	rows := func(want string) {
		t.Helper()
		run("SELECT count(*) FROM pgms_tx", query.TxIdle)
		if got := qp.result.Sets[0].Rows[0][0]; got != want {
			t.Errorf("%s rows, want %s", got, want)
		}
	}
	rollback := func() {
		t.Helper()
		transactionItem(t, a, "Rollback Transaction").Action()
		answerDelete(t, a, false)
		drainUntil(t, a, idle, "ROLLBACK")
		if qp.tx != query.TxIdle || qp.session != sess || !strings.HasPrefix(a.statusText, "Rolled back") {
			t.Fatalf("after Rollback: %v, %q", qp.tx, a.statusText)
		}
	}
	run("CREATE TEMP TABLE pgms_tx (a int UNIQUE DEFERRABLE INITIALLY DEFERRED)", query.TxIdle)

	run("BEGIN; INSERT INTO pgms_tx VALUES (1)", query.TxActive)
	if !strings.HasPrefix(a.statusText, "Transaction left open") {
		t.Errorf("status %q", a.statusText)
	}
	transactionItem(t, a, "Commit Transaction").Action()
	drainUntil(t, a, idle, "COMMIT")
	if qp.tx != query.TxIdle || qp.session != sess || !strings.HasPrefix(a.statusText, "Committed") {
		t.Fatalf("after Commit: %v, %q", qp.tx, a.statusText)
	}
	rows("1")

	run("BEGIN; INSERT INTO pgms_tx VALUES (2)", query.TxActive)
	rollback()
	run("BEGIN; SELECT 1/0", query.TxFailed)
	rollback()
	rows("1")

	run("BEGIN; INSERT INTO pgms_tx VALUES (1)", query.TxActive)
	transactionItem(t, a, "Commit Transaction").Action()
	drainUntil(t, a, idle, "the refused COMMIT")
	if qp.tx != query.TxIdle || !strings.Contains(a.alertDialog().Message(), "nothing it did was kept") {
		t.Errorf("refused COMMIT: %v, alert %q", qp.tx, a.alertDialog().Message())
	}
	a.alertDialog().Hide()
	rows("1")
}
