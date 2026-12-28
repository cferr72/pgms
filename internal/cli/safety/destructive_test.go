package safety

import (
	"fmt"
	"slices"
	"testing"
)

func TestDestructive(t *testing.T) {
	for _, c := range []struct {
		script string
		want   []string // "line verb object"
	}{
		// A WHERE of its own, and one that is not.
		{"DELETE FROM app.t", []string{"1 DELETE app.t"}},
		{`UPDATE app."my t" SET a = 1`, []string{`1 UPDATE app."my t"`}},
		{"DELETE FROM t WHERE id = 1; UPDATE t SET a = 1 WHERE true", nil},
		{"DELETE FROM t WHERE CURRENT OF c", nil},
		{"UPDATE t SET a = (SELECT max(b) FROM s WHERE s.id = 1)", []string{"1 UPDATE t"}},
		{"DELETE FROM t RETURNING (SELECT 1 FROM s WHERE s.id = t.id)", []string{"1 DELETE t"}},
		{"UPDATE ONLY (app.t) AS x SET a = 1", []string{"1 UPDATE app.t"}},
		{"DELETE FROM t * x", []string{"1 DELETE t"}},
		{"DELETE FROM t -- WHERE id = 1", []string{"1 DELETE t"}},
		{`UPDATE t SET a = 'WHERE', "where" = $$ WHERE $$ /* WHERE */`, []string{"1 UPDATE t"}},
		{"SELECT 'DELETE FROM t' -- DROP TABLE t\n/* TRUNCATE t */", nil},

		// The next statement's WHERE is not this one's.
		{"DELETE FROM t;\nSELECT * FROM t WHERE a = 1;\n\nTRUNCATE t", []string{"1 DELETE t", "4 TRUNCATE t"}},
		{"SELECT 1;\r\nDELETE\r\nFROM t\r\n", []string{"2 DELETE t"}},

		// A join is a limit only through the WHERE: the server refuses the target
		// inside USING and FROM.
		{"DELETE FROM t USING s WHERE s.id = t.id; UPDATE t SET a = 1 FROM s WHERE s.id = t.id", nil},
		{"DELETE FROM t USING s JOIN r ON r.id = s.id", []string{"1 DELETE t"}},
		{"UPDATE t SET a = s.a FROM s JOIN r USING (id)", []string{"1 UPDATE t"}},

		// WITH: each query is a statement of its own.
		{"WITH c AS (SELECT * FROM t WHERE a = 1) DELETE FROM t", []string{"1 DELETE t"}},
		{"WITH c AS (SELECT 1 AS id) DELETE FROM t USING c WHERE c.id = t.id", nil},
		{"WITH d AS (DELETE FROM t RETURNING *)\nINSERT INTO u SELECT * FROM d WHERE id = 1", []string{"1 DELETE t"}},
		{"WITH d AS NOT MATERIALIZED (DELETE FROM t WHERE id = 1 RETURNING *) UPDATE u SET a = 1", []string{"1 UPDATE u"}},
		{"WITH d AS (WITH e AS (SELECT 1) DELETE FROM t RETURNING *) SELECT * FROM d", []string{"1 DELETE t"}},
		{"WITH RECURSIVE c(id) AS (SELECT 1) SEARCH DEPTH FIRST BY id SET o DELETE FROM t", []string{"1 DELETE t"}},
		{"CREATE TABLE u AS WITH d AS (DELETE FROM t RETURNING *) SELECT * FROM d", []string{"1 DELETE t"}},
		{"COPY (DELETE FROM t RETURNING id) TO STDOUT", []string{"1 DELETE t"}},

		// TRUNCATE and DROP.
		{"TRUNCATE TABLE ONLY a, b.c * RESTART IDENTITY CASCADE", []string{"1 TRUNCATE a, b.c"}},
		{"DROP TABLE IF EXISTS a, b.c CASCADE", []string{"1 DROP TABLE a, b.c"}},
		{"DROP DATABASE IF EXISTS d WITH (FORCE)", []string{"1 DROP DATABASE d"}},
		{"DROP SCHEMA IF EXISTS a, b CASCADE; DROP SCHEMA c; DROP SCHEMA d RESTRICT", []string{"1 DROP SCHEMA a, b"}},
		{"DROP VIEW v CASCADE; DROP INDEX i; DROP FOREIGN TABLE f; ALTER TABLE t DROP COLUMN c", nil},

		// Temporary tables: pg_temp, or created as one here and not dropped since.
		{"DELETE FROM pg_temp.t; TRUNCATE pg_temp.t; DROP TABLE pg_temp.t", nil},
		{"CREATE TEMP TABLE IF NOT EXISTS W (a int); DELETE FROM w; DROP TABLE w, x; DROP TABLE w",
			[]string{"1 DROP TABLE x", "1 DROP TABLE w"}},
		{"CREATE TABLE pg_temp.w (a int); UPDATE w SET a = 1; UPDATE public.w SET a = 1", []string{"1 UPDATE public.w"}},
		{"SELECT 1 AS a INTO TEMPORARY w; TRUNCATE w", nil},
		{"CREATE TABLE w (a int); DELETE FROM w", []string{"1 DELETE w"}},
		{"DELETE FROM w; CREATE TEMP TABLE w (a int)", []string{"1 DELETE w"}},
		{`CREATE TEMP TABLE w (a int); DELETE FROM "W"`, []string{`1 DELETE "W"`}},

		// What runs, and what does not yet.
		{"EXPLAIN DELETE FROM t; EXPLAIN (ANALYZE off) DELETE FROM t", nil},
		{"EXPLAIN ANALYZE DELETE FROM t", []string{"1 DELETE t"}},
		{"PREPARE q AS DELETE FROM t", nil},
		{"PREPARE q (int) AS DELETE FROM t;\nEXECUTE q (1);\nEXECUTE r", []string{"2 DELETE t"}},
		{"DO $$ BEGIN DELETE FROM t; DROP TABLE t; END $$", nil},
		{"CREATE FUNCTION f() RETURNS void LANGUAGE sql BEGIN ATOMIC DELETE FROM t; END; DROP TABLE v", []string{"1 DROP TABLE v"}},
		{"CREATE RULE r AS ON INSERT TO t DO INSTEAD DELETE FROM u", nil},

		// The words, not the statements.
		{"SELECT delete FROM t; SELECT update, t.update FROM t; SELECT count(*) delete FROM t", nil},
		{"WITH c AS (SELECT 1) SELECT delete FROM c", nil},
		{"SELECT * FROM t FOR UPDATE; SELECT * FROM t FOR NO KEY UPDATE", nil},
		{"GRANT SELECT, UPDATE, DELETE ON t TO u; REVOKE TRUNCATE ON t FROM u", nil},
		{"CREATE TABLE t (a int REFERENCES s ON DELETE CASCADE ON UPDATE SET NULL)", nil},
		{"INSERT INTO t VALUES (1) ON CONFLICT (a) DO UPDATE SET a = 2", nil},
		{"MERGE INTO t USING s ON s.id = t.id WHEN MATCHED THEN DELETE", nil},
	} {
		var got []string
		for _, d := range Destructive(c.script) {
			got = append(got, fmt.Sprintf("%d %s %s", d.Line, d.Verb, d.Object))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%q:\n got %q\nwant %q", c.script, got, c.want)
		}
	}
	if d := Destructive("SELECT 1; DROP TABLE t"); len(d) != 1 || d[0].Statement != 1 {
		t.Errorf("DROP TABLE's statement: %+v, want index 1", d)
	}
}
