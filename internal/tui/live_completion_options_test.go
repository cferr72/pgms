//go:build livedb

package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/tui/sqlparse"
)

// TestLiveCompletionOptions runs every option and value of optionLists and
// indexParameters: a server takes the ones of its version and before, and
// refuses the later ones. Then every name readCompletionNames marks as refused
// is refused.
//
//	PGSERVICEFILE=~/.pg_service.conf PGPASSFILE=~/.pgpass go test -tags livedb ./internal/tui -run TestLiveCompletionOptions -livedb 'service=pg18'
func TestLiveCompletionOptions(t *testing.T) {
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	o, err := pgmo.ParseConnectionString(*livedb)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	sc, err := db.Connect(ctx, config.Connection{
		Host: o.Host, Port: o.Port, Database: o.Database, User: o.User,
		Service: o.Service, SSLMode: o.SSLMode, SSLRootCert: o.SSLRootCert,
	}, db.RoleExplorer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sc.Close)
	s := sc.Server
	conn, err := s.OpenSession(ctx, "", pgmo.SessionHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	exec := func(sql string) error { _, err := conn.Exec(ctx, sql, pgx.QueryExecModeSimpleProtocol); return err }
	schema := fmt.Sprintf("pgms_test_%d", time.Now().UnixNano())
	for _, sql := range []string{
		"CREATE SCHEMA " + schema, "SET search_path = " + schema,
		"CREATE TABLE t (a integer PRIMARY KEY, b text, r int4range, v tsvector)", "CREATE VIEW w AS SELECT * FROM t",
		"CREATE MATERIALIZED VIEW m AS SELECT 1 AS a, 'x'::text AS b", "CREATE TABLE h (a integer) PARTITION BY HASH (a)",
		"CREATE INDEX i_btree ON t (b)", "CREATE INDEX i_hash ON t USING hash (a)", "CREATE INDEX i_gist ON t USING gist (r)",
		"CREATE INDEX i_spgist ON t USING spgist (r)", "CREATE INDEX i_gin ON t USING gin (v)", "CREATE INDEX i_brin ON t USING brin (a)",
	} {
		if err := exec(sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	defer func() {
		if _, err := conn.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	}()

	version := s.Version()
	check := func(sql string, since pgmo.ServerVersion) {
		t.Helper()
		err := exec(sql)
		if want := version >= since; (err == nil) != want {
			t.Errorf("%s: %v, want it taken = %v", sql, err, want)
		}
	}
	// An option that needs company or a value of its own.
	values := map[string]string{
		"BUFFER_USAGE_LIMIT": "'256kB'", "PARALLEL": "1", "TABLESPACE": "pg_default", "DELIMITER": "'|'", "NULL": "'x'", "DEFAULT": "'y'",
		"QUOTE": "'\"', FORMAT csv", "ESCAPE": "'\"', FORMAT csv", "ENCODING": "'UTF8'", "FORCE_NOT_NULL": "(b), FORMAT csv",
		"FORCE_NULL": "(b), FORMAT csv", "FORCE_QUOTE": "(b), FORMAT csv", "FORCE_ARRAY": "on, FORMAT json",
		"REJECT_LIMIT": "1, ON_ERROR ignore", "FREEZE": "on", "SERIALIZE": "text, ANALYZE", "WAL": "on, ANALYZE", "TIMING": "on, ANALYZE", "IO": "on, ANALYZE",
		"autovacuum_freeze_max_age": "200000", "autovacuum_multixact_freeze_max_age": "20000", "autovacuum_vacuum_cost_limit": "10",
		"toast_tuple_target": "200", "fillfactor": "50", "gin_pending_list_limit": "64", "vacuum_max_eager_freeze_failure_rate": "0.1",
	}
	each := func(options []sqlOption, statement func(option string) string) {
		t.Helper()
		if len(options) == 0 {
			t.Error("an empty list")
		}
		for _, o := range options {
			assign := " "
			if o.name == strings.ToLower(o.name) {
				assign = " = "
			}
			value := values[strings.TrimPrefix(o.name, "toast.")]
			if value == "" && len(o.values) == 0 {
				value = "1"
			}
			if value != "" {
				check(statement(o.name+assign+value), o.since)
			}
			if value != "" && o.name != "SERIALIZE" {
				continue
			}
			for _, v := range o.values {
				if o.name == "SERIALIZE" {
					v += ", ANALYZE"
				}
				check(statement(o.name+assign+v), max(o.since, o.newer[strings.TrimSuffix(v, ", ANALYZE")]))
			}
		}
	}
	list := func(before, after string) func(string) string {
		return func(option string) string { return before + " (" + option + ")" + after }
	}
	lists := optionLists
	each(lists[sqlparse.OptionsExplain], list("EXPLAIN", " SELECT 1"))
	each(lists[sqlparse.OptionsVacuum], func(option string) string {
		if strings.HasPrefix(option, "ONLY_DATABASE_STATS") {
			return "VACUUM (" + option + ")" // takes no table
		}
		return "VACUUM (" + option + ") t"
	})
	each(lists[sqlparse.OptionsAnalyze], list("ANALYZE", " t"))
	each(lists[sqlparse.OptionsReindex], list("REINDEX", " TABLE t"))
	each(lists[sqlparse.OptionsCluster], list("CLUSTER", " t USING t_pkey"))
	if version >= pgmo.PostgreSQL19 {
		each(lists[sqlparse.OptionsRepack], list("REPACK", " t"))
	}
	each(lists[sqlparse.OptionsCopyFrom], func(option string) string {
		switch option {
		case "FORMAT binary", "HEADER match": // /dev/null has neither a signature nor a header
			return "SELECT 1"
		case "FREEZE on":
			return "TRUNCATE t; COPY t FROM '/dev/null' WITH (FREEZE on)"
		}
		return "COPY t FROM '/dev/null' WITH (" + option + ")"
	})
	each(lists[sqlparse.OptionsCopyTo], list("COPY t TO '/dev/null' WITH", ""))
	each(lists[sqlparse.OptionsTable], list("ALTER TABLE t SET", ""))
	each(lists[sqlparse.OptionsTable], list("ALTER MATERIALIZED VIEW m SET", ""))
	each(lists[sqlparse.OptionsView], list("ALTER VIEW w SET", ""))
	each(lists[sqlparse.OptionsColumn], list("ALTER TABLE t ALTER COLUMN a SET", ""))
	check("CREATE TABLE h0 PARTITION OF h FOR VALUES WITH (MODULUS 2, REMAINDER 0)", 0)
	for method, options := range indexParameters {
		each(options, list("ALTER INDEX i_"+method+" SET", ""))
	}

	// Every name marked as refused.
	quote := pgsql.QuoteIdent
	for _, use := range []struct {
		kind sqlparse.DDLKind
		use  sqlparse.DDLUse
		sql  func(name string) string
	}{
		{sqlparse.DDLRole, sqlparse.DDLDropped, func(n string) string { return "DROP ROLE " + quote(n) }},
		{sqlparse.DDLRole, sqlparse.DDLAltered, func(n string) string { return "ALTER ROLE " + quote(n) + " CONNECTION LIMIT 7" }},
		{sqlparse.DDLRole, sqlparse.DDLOwned, func(n string) string { return "DROP OWNED BY " + quote(n) }},
		{sqlparse.DDLRole, sqlparse.DDLMember, func(n string) string { return "GRANT pg_monitor TO " + quote(n) }},
		{sqlparse.DDLTablespace, sqlparse.DDLStored, func(n string) string { return "ALTER TABLE t SET TABLESPACE " + quote(n) }},
	} {
		names, err := readCompletionNames(ctx, sc, "postgres", use.kind)
		if err != nil {
			t.Fatal(err)
		}
		refused := 0
		for _, n := range names {
			if n.refused&use.use == 0 {
				continue
			}
			refused++
			tx, err := conn.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, use.sql(n.name)); err == nil {
				t.Errorf("%s is taken", use.sql(n.name))
			}
			if err := tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if refused == 0 {
			t.Errorf("no name is refused for use %d", use.use)
		}
	}
	for _, kind := range []sqlparse.DDLKind{sqlparse.DDLDatabase, sqlparse.DDLExtension, sqlparse.DDLIndexMethod, sqlparse.DDLIndex} {
		if names, err := readCompletionNames(ctx, sc, "postgres", kind); err != nil || len(names) == 0 {
			t.Errorf("kind %d: %v, %v", kind, names, err)
		}
	}
	if _, err := readCompletionNames(ctx, sc, "postgres", sqlparse.DDLTrigger); err != nil {
		t.Error(err)
	}
}
