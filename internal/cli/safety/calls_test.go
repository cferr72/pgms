package safety

import (
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/cli/spec"
)

// callPlaces are valid statements with CALL wherever an expression may start:
// each is admin once CALL is an admin function's. from is the first major
// version that takes it, before the first that no longer does (0 for all);
// TestLiveCallPlaces has the servers confirm they parse.
var callPlaces = []struct {
	sql          string
	from, before int
}{
	{"SELECT CALL", 0, 0},
	{"SELECT ALL CALL", 0, 0},
	{"SELECT DISTINCT CALL", 0, 0},
	{"SELECT DISTINCT ON (1) CALL", 0, 0},
	{"SELECT DISTINCT ON (CALL) 1", 0, 0},
	{"SELECT 1, CALL AS x", 0, 0},
	{"SELECT - CALL::text::int", 0, 0},
	{"SELECT 1 OPERATOR(pg_catalog.+) CALL::text::int", 0, 0},
	{"SELECT NOT CALL", 0, 0},
	{"SELECT true AND CALL OR CALL", 0, 0},
	{"SELECT concat(VARIADIC ARRAY[CALL])", 0, 0},
	{"SELECT concat(VARIADIC string_to_array(CALL::text, ','))", 0, 0},
	{"SELECT format(VARIADIC CALL::text::text[])", 0, 0},
	{"SELECT now() AT TIME ZONE CALL::text", 0, 0},
	{"SELECT overlay('abc' PLACING CALL::text FROM 1 FOR 2)", 0, 0},
	{"SELECT overlay('abc' PLACING 'x' FROM CALL::text::int FOR CALL::text::int)", 0, 0},
	{"SELECT trim(BOTH CALL::text FROM 'x')", 0, 0},
	{"SELECT trim(LEADING FROM CALL::text)", 0, 0},
	{"SELECT trim(TRAILING CALL::text FROM 'x')", 0, 0},
	{"SELECT substring('abc' FROM CALL::text FOR '#')", 0, 0},
	{"SELECT substring('abc' SIMILAR CALL::text ESCAPE CALL::text)", 0, 0},
	{"SELECT position(CALL::text IN 'x')", 0, 0},
	{"SELECT extract(year FROM CALL::text::date)", 0, 0},
	{"SELECT CAST(CALL AS text)", 0, 0},
	{"SELECT coalesce(NULL, CALL), greatest(CALL), nullif(CALL, true)", 0, 0},
	{"SELECT CASE CALL WHEN true THEN 1 END", 0, 0},
	{"SELECT CASE true WHEN CALL THEN 1 END", 0, 0},
	{"SELECT CASE WHEN true THEN CALL ELSE CALL END", 0, 0},
	{"SELECT 'x' LIKE CALL::text ESCAPE CALL::text", 0, 0},
	{"SELECT 'x' NOT ILIKE CALL::text", 0, 0},
	{"SELECT 'x' SIMILAR TO CALL::text", 0, 0},
	{"SELECT true BETWEEN SYMMETRIC CALL AND CALL", 0, 0},
	{"SELECT true IS DISTINCT FROM CALL", 0, 0},
	{"SELECT true IN (CALL), true = ANY (ARRAY[CALL])", 0, 0},
	{"SELECT ROW(1, CALL), (1, CALL)", 0, 0},
	{"SELECT (ARRAY[1])[CALL::text::int], (ARRAY[1])[1:CALL::text::int]", 0, 0},
	{"SELECT 'a' COLLATE \"C\" < CALL::text", 0, 0},
	{"SELECT make_date(year => CALL::text::int, month => 1, day => 1)", 0, 0},
	{"SELECT count(DISTINCT CALL) FILTER (WHERE CALL)", 0, 0},
	{"SELECT string_agg('a', ',' ORDER BY CALL)", 0, 0},
	{"SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY CALL::text::float)", 0, 0},
	{"SELECT sum(1) OVER (PARTITION BY CALL ORDER BY CALL)", 0, 0},
	{"SELECT sum(1) OVER (ROWS CALL::text::int PRECEDING)", 0, 0},
	{"SELECT sum(1) OVER (ORDER BY 1 ROWS BETWEEN CALL::text::int PRECEDING AND CALL::text::int FOLLOWING)", 0, 0},
	{"SELECT sum(1) OVER (ORDER BY 1 GROUPS CALL::text::int PRECEDING)", 0, 0},
	{"SELECT sum(1) OVER (ORDER BY 1 RANGE CALL::text::int PRECEDING)", 0, 0},
	{"SELECT sum(1) OVER w FROM pg_catalog.pg_class WINDOW w AS (PARTITION BY CALL)", 0, 0},
	{"SELECT * FROM CALL", 0, 0},
	{"SELECT * FROM CALL AS g(i)", 0, 0},
	{"SELECT * FROM CALL WITH ORDINALITY g(i, n)", 0, 0},
	{"SELECT * FROM ONLY pg_catalog.pg_class, LATERAL CALL", 0, 0},
	{"SELECT * FROM ROWS FROM (CALL, CALL)", 0, 0},
	{"SELECT * FROM pg_catalog.pg_class c JOIN CALL ON CALL", 0, 0},
	{"SELECT * FROM pg_catalog.pg_class c CROSS JOIN CALL", 0, 0},
	{"SELECT * FROM pg_catalog.pg_class TABLESAMPLE system (CALL::text::real) REPEATABLE (CALL::text::float)", 0, 0},
	{"SELECT 1 WHERE CALL", 0, 0},
	{"SELECT 1 GROUP BY CALL HAVING CALL", 0, 0},
	{"SELECT 1 GROUP BY ROLLUP (CALL), CUBE (CALL), GROUPING SETS (CUBE (CALL), CALL)", 0, 0},
	{"SELECT 1 ORDER BY CALL", 0, 0},
	{"SELECT 1 ORDER BY 1 DESC NULLS LAST, CALL", 0, 0},
	{"SELECT 1 LIMIT CALL::text::int OFFSET CALL::text::int", 0, 0},
	{"SELECT 1 OFFSET CALL ROWS", 0, 0},
	{"SELECT 1 FETCH FIRST (CALL::text::int) ROWS ONLY", 0, 0},
	{"SELECT 1 FETCH NEXT (CALL::text::int) ROWS ONLY", 0, 0},
	{"SELECT 1 UNION ALL SELECT CALL::text::int", 0, 0},
	{"VALUES (1, CALL)", 0, 0},
	{"WITH a(x) AS (SELECT CALL), b(y) AS NOT MATERIALIZED (SELECT 1) SELECT * FROM a, b", 0, 0},
	{"WITH a(x) AS (SELECT 1), b(y) AS (SELECT CALL) SELECT * FROM a, b", 0, 0},
	{"WITH a(x) AS (SELECT 1) SELECT CALL FROM a", 0, 0},
	{"SELECT xmlelement(name a, xmlattributes(CALL AS b), CALL)", 0, 0},
	{"SELECT xmlparse(DOCUMENT CALL::text)", 0, 0},
	{"SELECT xmlparse(CONTENT CALL::text)", 0, 0},
	{"SELECT xmlserialize(CONTENT CALL::text::xml AS text)", 0, 0},
	{"SELECT xmlpi(name a, CALL::text)", 0, 0},
	{"SELECT xmlroot('<a/>'::xml, VERSION CALL::text)", 0, 0},
	{"SELECT xmlexists('/a' PASSING BY REF CALL)", 0, 0},
	{"SELECT * FROM xmltable('/a' PASSING CALL COLUMNS a int PATH 'a')", 0, 0},
	{"SELECT * FROM xmltable('/a' PASSING ('<a/>'::xml) COLUMNS a int PATH CALL::text DEFAULT CALL::text::int)", 0, 0},
	{"SELECT * FROM xmltable('/a' PASSING ('<a/>'::xml) COLUMNS a int \"path\" CALL::text)", 0, 17},
	{"SELECT json_object('a': CALL)", 16, 0},
	{"SELECT json_object('a' VALUE CALL)", 16, 0},
	{"SELECT json_array(1, CALL)", 16, 0},
	{"SELECT json_value(jsonb '1', '$' PASSING CALL AS x)", 17, 0},
	{"SELECT json_value(jsonb '1', '$' RETURNING bool DEFAULT CALL ON EMPTY)", 17, 0},
	{"SELECT * FROM json_table(CALL::text::jsonb, '$' COLUMNS (a int PATH '$'))", 17, 0},
	{"SELECT * FROM json_table(jsonb '1', '$' PASSING CALL AS x COLUMNS (a int PATH '$'))", 17, 0},
	{"INSERT INTO pg_temp.t (a) VALUES (CALL::text::int) ON CONFLICT (a) DO UPDATE SET (a, b) = (CALL::text::int, 1) WHERE CALL RETURNING CALL", 0, 0},
	{"INSERT INTO pg_temp.t AS u (a) SELECT CALL::text::int", 0, 0},
	{"INSERT INTO pg_temp.t VALUES (1) RETURNING WITH (OLD AS o, NEW AS n) CALL", 18, 0},
	{"UPDATE pg_temp.t SET a = CALL::text::int, (b, c) = ROW(1, CALL::text::int) FROM CALL WHERE CALL RETURNING CALL", 0, 0},
	{"DELETE FROM pg_temp.t USING CALL WHERE CALL", 0, 0},
	{"MERGE INTO pg_temp.t USING CALL ON CALL WHEN MATCHED AND CALL THEN DELETE", 0, 0},
	{"MERGE INTO pg_temp.t USING CALL ON true WHEN NOT MATCHED THEN INSERT (a, b) VALUES (1, CALL::text::int)", 0, 0},
	{"EXPLAIN ANALYZE SELECT CALL", 0, 0},
	{"EXPLAIN (ANALYZE) (SELECT CALL)", 0, 0},
	{"EXPLAIN (\"analyze\", COSTS off) SELECT CALL", 0, 0},
	{"DECLARE c CURSOR FOR SELECT CALL", 0, 0},
	{"COPY (SELECT CALL) TO STDOUT (FORMAT csv)", 0, 0},
	{"COPY pg_temp.t (a) FROM STDIN WHERE CALL", 0, 0},
	{"CREATE TABLE pg_temp.n AS SELECT CALL", 0, 0},
	{"CREATE TEMP TABLE n PARTITION OF t FOR VALUES IN (CALL)", 0, 0},
	{"CREATE TEMP TABLE n PARTITION OF t FOR VALUES FROM (CALL) TO (CALL)", 0, 0},
	{"ALTER TABLE pg_temp.t ALTER a TYPE bool USING CALL", 0, 0},
	{"ALTER TABLE pg_temp.t ALTER COLUMN a SET DATA TYPE bool USING CALL", 0, 0},
	{"ALTER TABLE pg_temp.t ADD COLUMN x numeric(10,2), ADD y bool DEFAULT CALL", 0, 0},
	{"ALTER TABLE pg_temp.t ADD CONSTRAINT k CHECK (CALL)", 0, 0},
	{"ALTER TABLE pg_temp.t ATTACH PARTITION p FOR VALUES IN (CALL)", 0, 0},
	{"ALTER DOMAIN d ADD CHECK (CALL)", 0, 0},
}

// place puts call at every CALL of sql.
func place(sql, call string) string { return strings.ReplaceAll(sql, "CALL", call) }

func TestCallPlaces(t *testing.T) {
	for _, tc := range callPlaces {
		for _, call := range []string{
			"pg_terminate_backend(1)",
			"pg_catalog . pg_terminate_backend /* x */ (1)",
			"radu.pg_catalog.pg_terminate_backend(1)",
			`"pg_terminate_backend"(1)`,
			`U&"pg\005fterminate_backend"(1)`,
			`U&"pg!005fterminate_backend" UESCAPE '!' (1)`,
		} {
			if sql := place(tc.sql, call); Classify(sql).Class != spec.ClassAdmin {
				t.Errorf("%s: %s, want admin", sql, Classify(sql).Class)
			}
		}
		// Each place on its own: another's call must not hide a miss.
		for n := strings.Count(tc.sql, "CALL"); n > 1; n-- {
			parts := strings.Split(tc.sql, "CALL")
			var b strings.Builder
			for i, p := range parts {
				b.WriteString(p)
				switch {
				case i == len(parts)-1:
				case i == n-1:
					b.WriteString("pg_terminate_backend(1)")
				default:
					b.WriteString("true")
				}
			}
			if Classify(b.String()).Class != spec.ClassAdmin {
				t.Errorf("%s: %s, want admin", b.String(), Classify(b.String()).Class)
			}
		}
	}
}

// TestNotCalls: a name and '(' that calls nothing stays read, without flags,
// or — in a write or DDL — sets no exec flag.
func TestNotCalls(t *testing.T) {
	for _, sql := range []string{
		"WITH RECURSIVE a(x) AS (SELECT 1), b(y) AS MATERIALIZED (SELECT 2) SELECT * FROM a, b",
		"WITH RECURSIVE a(x, y) AS (SELECT 1, 2) SEARCH DEPTH FIRST BY x, y SET o, b(z) AS (SELECT 1) SELECT * FROM a, b",
		"SELECT * FROM unnest(ARRAY[1]) WITH ORDINALITY u(x, n)",
		"SELECT * FROM unnest(ARRAY[1]) WITH ORDINALITY AS u(x, n)",
		"SELECT * FROM s.name n(a) JOIN value v(b) ON true JOIN (SELECT 1) \"q\"(c) USING (c)",
		"SELECT * FROM json_to_recordset('[]') AS x(a varchar(3), b public.vector(3), \"c\" numeric(4,1))",
		"SELECT 1 GROUP BY ROLLUP (a), b, CUBE (c), GROUPING SETS ((a), ROLLUP (b), CUBE (c))",
		"SELECT sum(x) OVER (PARTITION BY (a) ORDER BY (b)) FROM t GROUP BY (a) ORDER BY (b)",
		"SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY x) FILTER (WHERE y) OVER () FROM t",
		"SELECT x AT TIME ZONE ('utc'), y LIKE ('a') ESCAPE ('b'), y NOT LIKE ('a'), y NOT ILIKE ('a'), y SIMILAR TO ('a')",
		"SELECT (a, b) OVERLAPS (c, d), a OPERATOR(pg_catalog.=) b, a IN (1), a = ANY (b)",
		"SELECT 'x'::bit varying(3), '1'::interval day to second(3), interval '1' second (2), x::time(3) with time zone",
		"SELECT * FROM t FETCH FIRST (5) ROWS ONLY",
		"SELECT x::db.s.vector(3), CAST(x AS s.vector(3)) FROM t",
		"SELECT * FROM json_table(js, '$' AS p COLUMNS (a int PATH '$.a', NESTED PATH '$.b' AS n COLUMNS (b varchar(3) PATH '$')))",
		"SELECT xmlparse(DOCUMENT ('<a/>')), xmlserialize(CONTENT (x) AS varchar(10))",
		"SELECT current_timestamp(3), localtime(0), left('abc', 1), right('abc', 1), current_schema()",
		"SELECT set_config('search_path', '', false), set_config('standard_conforming_strings', 'on', true)",
		"COPY (SELECT 1) TO STDOUT (FORMAT csv, FORCE_QUOTE (a))",
		"SET \"work_mem\" = '1MB'",
		"SET standard_conforming_strings = on",
		"SET standard_conforming_strings TO DEFAULT",
		"EXPLAIN (\"analyze\" 'off') DELETE FROM t",
	} {
		if sc := Classify(sql); sc.Class != spec.ClassRead || sc.Flags != 0 {
			t.Errorf("%s: %s %v %q", sql, sc.Class, sc.Flags.Names(), sc.Statements[0].Reason)
		}
	}
	for _, sql := range []string{
		"INSERT INTO s.t (a) VALUES (1) ON CONFLICT (a) DO UPDATE SET (a, b) = (1, 2)",
		"INSERT INTO name (a) VALUES (1)",
		"INSERT INTO t AS name (a) VALUES (1)",
		"UPDATE name SET (a, b) = (1, 2)",
		"MERGE INTO t USING s ON true WHEN NOT MATCHED THEN INSERT (a) VALUES (1)",
		"ALTER TABLE t ADD c public.vector(3), ADD COLUMN name vector(3), ADD PRIMARY KEY (a) INCLUDE (b), ADD FOREIGN KEY (a) REFERENCES s.p (b)",
		"ALTER TABLE t ADD CONSTRAINT x EXCLUDE USING gist (a WITH =), ADD EXCLUDE (b WITH =), ADD UNIQUE (c)",
		"ALTER TABLE t ALTER c SET DEFAULT public.f()",
		"CREATE TABLE t (a int DEFAULT public.f() CHECK (public.f() > 0))",
		"CREATE TABLE t PARTITION OF p FOR VALUES WITH (MODULUS 4, REMAINDER 0)",
	} {
		if sc := Classify(sql); sc.Flags.Has(FlagExec) {
			t.Errorf("%s: %v", sql, sc.Flags.Names())
		}
	}
}
