package safety

import (
	"fmt"
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/cli/spec"
)

// TestWrites: the writes a command tag counts, with their folded names and
// the kinds of change each may make, one per line.
func TestWrites(t *testing.T) {
	for _, tc := range []struct{ sql, want string }{
		{"UPDATE t SET x = 1", "UPDATE [t] [UPDATE]"},
		{`DELETE FROM App."My ""T" a USING b`, `DELETE [app My "T] [DELETE]`},
		{"UPDATE ONLY db.s.T * SET x = 1", "UPDATE [db s t] [UPDATE] only"},
		{"UPDATE ONLY (t) SET x = 1", "UPDATE [t] [UPDATE] only"},
		{"INSERT INTO t VALUES (1)", "INSERT [t] [INSERT]"},
		{"INSERT INTO t AS u (a) SELECT 1 ON CONFLICT (a) DO UPDATE SET a = 2", "INSERT [t] [INSERT UPDATE]"},
		{"INSERT INTO t SELECT * FROM u FOR UPDATE", "INSERT [t] [INSERT]"},
		{"MERGE INTO t USING s ON t.id = s.id WHEN MATCHED THEN DELETE WHEN NOT MATCHED THEN INSERT VALUES (1)",
			"MERGE [t] [DELETE INSERT]"},
		{"WITH x AS (SELECT 1) DELETE FROM t USING x", "DELETE [t] [DELETE]"},
		{"COPY s.t (a) FROM '/tmp/x'", "COPY FROM [s t] [INSERT]"},
		{"PREPARE q AS DELETE FROM t;\nEXECUTE q", "DELETE [t] [DELETE]"},
		// A column called update, a row lock, an EXPLAIN that runs nothing.
		{"SELECT update, t.update FROM t", ""},
		{"SELECT update FROM t FOR NO KEY UPDATE", ""},
		{"EXPLAIN DELETE FROM t", ""},
		{"COPY t TO STDOUT", ""},
		// Created earlier in the script; not later, nor as a partition.
		{"CREATE TEMP TABLE IF NOT EXISTS W (a int); INSERT INTO w VALUES (1)", "INSERT [w] [INSERT] created"},
		{"SELECT 1 AS a INTO TEMP w; DELETE FROM pg_temp.w", "DELETE [pg_temp w] [DELETE] created"},
		{"(SELECT 1 AS a INTO w); DELETE FROM w", "DELETE [w] [DELETE] created"},
		{"DELETE FROM w; CREATE TABLE w (a int)", "DELETE [w] [DELETE]"},
		{"CREATE TABLE w PARTITION OF p DEFAULT; DELETE FROM w", "DELETE [w] [DELETE]"},
		{`DELETE FROM U&"\0074"`, `DELETE [] [DELETE] a U&"…" name, whose escapes the check does not read`},
		{"DELETE FROM a.b.c.d", "DELETE [] [DELETE] no table name the check can read"},
	} {
		var got []string
		for _, w := range Classify(tc.sql).Writes() {
			s := fmt.Sprintf("%s %v %v", w.Verb, w.Parts, w.Events)
			if w.Only {
				s += " only"
			}
			if w.Created {
				s += " created"
			}
			if w.Unresolvable != "" {
				s += " " + w.Unresolvable
			}
			got = append(got, s)
		}
		if strings.Join(got, "\n") != tc.want {
			t.Errorf("%s\n got %q\nwant %q", tc.sql, got, tc.want)
		}
	}
	// EXECUTE's write is on its own line, not PREPARE's.
	if w := Classify("PREPARE q AS DELETE FROM t;\nEXECUTE q").Writes(); len(w) != 1 || w[0].Line != 2 {
		t.Errorf("EXECUTE's write %+v, want line 2", w)
	}
}

// TestUncountedAndRewires: what sets the two flags --max-rows-affected reads,
// and what does not.
func TestUncountedAndRewires(t *testing.T) {
	const both = FlagUncounted | FlagRewires
	for sql, want := range map[string]Flag{
		"WITH d AS (DELETE FROM t RETURNING *) INSERT INTO u SELECT * FROM d":             FlagUncounted,
		"EXPLAIN (ANALYZE) UPDATE t SET x = 1":                                            FlagUncounted,
		"PREPARE q AS DELETE FROM t; EXPLAIN ANALYZE EXECUTE q":                           FlagUncounted,
		"EXPLAIN ANALYZE SELECT 1":                                                        0,
		"SELECT pg_notify('a', 'b')":                                                      0,
		"DROP SCHEMA s CASCADE":                                                           FlagUncounted,
		"DROP VIEW v":                                                                     0,
		"DROP TYPE ty CASCADE":                                                            FlagUncounted,
		"ALTER TYPE ty DROP ATTRIBUTE a CASCADE":                                          FlagUncounted,
		"ALTER EXTENSION e UPDATE":                                                        FlagUncounted,
		"ALTER TABLE IF EXISTS ONLY s.t DROP c":                                           FlagUncounted,
		"ALTER TABLE t * ADD COLUMN a int, DROP COLUMN IF EXISTS c":                       FlagUncounted,
		"ALTER TABLE t DROP identity":                                                     FlagUncounted,
		"ALTER TABLE t ALTER c TYPE numeric(5,2)":                                         FlagUncounted,
		"ALTER TABLE t ALTER COLUMN c SET DATA TYPE int USING c::int":                     FlagUncounted,
		"ALTER TABLE t ALTER COLUMN c SET EXPRESSION AS (a + 1)":                          FlagUncounted,
		"ALTER TABLE t ALTER COLUMN type SET NOT NULL, ALTER c DROP DEFAULT":              0,
		"ALTER TABLE t DROP CONSTRAINT k":                                                 0,
		"ALTER TABLE t ADD COLUMN rule int, ADD COLUMN trigger text":                      0,
		"ALTER TABLE t ENABLE ROW LEVEL SECURITY":                                         0,
		"ALTER TABLE t RENAME COLUMN a TO b":                                              0,
		"ALTER TABLE t RENAME TO u":                                                       FlagRewires,
		"ALTER TABLE t SET SCHEMA s":                                                      FlagRewires,
		"ALTER TABLE t ENABLE REPLICA TRIGGER g":                                          FlagRewires,
		"ALTER TABLE t DISABLE RULE r":                                                    FlagRewires,
		"ALTER TABLE t ATTACH PARTITION p DEFAULT":                                        FlagRewires,
		"ALTER TABLE t INHERIT p":                                                         FlagRewires,
		"ALTER TABLE t DROP c, ADD FOREIGN KEY (a) REFERENCES p":                          both,
		"ALTER SCHEMA s RENAME TO z":                                                      FlagRewires,
		"CREATE CONSTRAINT TRIGGER g AFTER DELETE ON t FOR EACH ROW EXECUTE FUNCTION f()": FlagRewires,
		"CREATE OR REPLACE RULE r AS ON DELETE TO t DO ALSO DELETE FROM u":                FlagRewires,
		"CREATE TABLE t (a int REFERENCES p ON DELETE CASCADE)":                           0,
	} {
		if got := Classify(sql).Flags & both; got != want {
			t.Errorf("%s: %v, want %v", sql, got.Names(), want.Names())
		}
	}
}

func TestCheckMaxRowsAffected(t *testing.T) {
	p := Policy{Allow: spec.ClassAdmin, Transaction: true, MaxRowsAffected: true}
	for _, tc := range []struct{ sql, refused, message string }{
		{"INSERT INTO t VALUES (1); SELECT nextval('s'); CREATE INDEX i ON t (x)", "", ""},
		{"UPDATE t SET x = 1; CALL p()", "CALL p (line 1): procedure p's body is unseen", "cannot count every row"},
		{"DO $$ x $$", "DO (line 1)", "cannot count"},
		{"SELECT public.f()", "function public.f", "cannot count"},
		{"TRUNCATE t", "TRUNCATE t (line 1)", "cannot count"},
		{"WITH d AS (DELETE FROM t RETURNING *) SELECT * FROM d", "WITH (line 1)", "cannot count"},
		{"CREATE RULE r AS ON DELETE TO t DO INSTEAD NOTHING;\nDELETE FROM t", "CREATE RULE r (line 1)", "before the script runs"},
		{"ALTER TABLE t RENAME TO u", "", ""}, // nothing written
		{"DELETE FROM a.b.c.d", "DELETE a.b.c.d (line 1): no table name", "cannot tell which table"},
		{"COMMIT; TRUNCATE t", "COMMIT (line 1)", "controls transactions"},
	} {
		b := Check(Classify(tc.sql), p)
		if tc.refused == "" {
			if b != nil {
				t.Errorf("%s: refused %s", tc.sql, b.Describe())
			}
			continue
		}
		if b == nil || !strings.Contains(b.Describe(), tc.refused) || !strings.Contains(b.Message, tc.message) {
			t.Errorf("%s: %+v, want %q and %q", tc.sql, b, tc.refused, tc.message)
		}
	}
	if b := Check(Classify("TRUNCATE t"), Policy{Allow: spec.ClassAdmin, Transaction: true}); b != nil {
		t.Errorf("without the limit: refused %s", b.Message)
	}
}
