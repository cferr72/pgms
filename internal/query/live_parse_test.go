//go:build livedb

package query

import (
	"context"
	"strings"
	"testing"
)

// TestLiveParse checks every statement without running any: syntax errors
// and unresolved names in planned statements are reported, each at its
// line, and the script after an error or a refusal is still checked.
func TestLiveParse(t *testing.T) {
	s := liveSession(t)
	ctx := context.Background()
	script := "CREATE TEMP TABLE pgms_parse_t (a int);\n" +
		"COPY pgms_parse_t FROM STDIN;\n" +
		"SELECT * FROM pgms_parse_missing;\n" +
		"SELEC 1;\n" +
		"CREATE TABLE pgms_parse_ddl (a nosuchtype);\n" +
		"INSERT INTO pg_temp.pgms_parse_t VALUES (1);\n"
	r := s.Parse(ctx, script)
	if r.Statements != 5 {
		t.Errorf("statements %d, want 5: %q", r.Statements, texts(r))
	}
	var codes []string
	var lines []int
	for _, m := range r.Messages {
		if m.Err != nil {
			codes = append(codes, m.Err.Code)
			lines = append(lines, m.Line)
		}
	}
	// The temp table was never created (nothing ran), so the INSERT into it
	// fails too; CREATE TABLE is a utility statement, its type unresolved.
	if strings.Join(codes, ",") != "42P01,42601,42P01" || len(lines) != 3 || lines[0] != 3 || lines[1] != 4 || lines[2] != 6 {
		t.Errorf("errors %v at %v: %q", codes, lines, texts(r))
	}
	if !strings.Contains(strings.Join(texts(r), "\n"), "FROM STDIN") {
		t.Errorf("COPY FROM STDIN not refused: %q", texts(r))
	}
	if q := s.Execute(ctx, "SELECT to_regclass('pg_temp.pgms_parse_t') IS NULL"); q.HasErrors() || q.Sets[0].Rows[0][0] != "t" {
		t.Errorf("the parsed CREATE ran: %q", texts(q))
	}
	if r.Tx != TxIdle {
		t.Errorf("tx %v after parse", r.Tx)
	}
}
