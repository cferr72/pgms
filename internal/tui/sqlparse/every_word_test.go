package sqlparse

import (
	"strings"
	"testing"
)

// Completion reads a statement at every word as it is typed, on the UI
// goroutine: none may panic, the name not typed yet included.
func TestStatementsReadAtEveryWord(t *testing.T) {
	for _, s := range []string{
		"ALTER ROLE r IN DATABASE d SET a.b TO 1",
		"ALTER USER ALL IN DATABASE d RESET ALL",
		"ALTER DATABASE d SET TIME ZONE LOCAL",
		"ALTER SYSTEM SET a = 1",
		"SET SESSION AUTHORIZATION r",
		"SET LOCAL TIME ZONE DEFAULT",
		"SET LOCAL ROLE = r",
		"SET SESSION SESSION AUTHORIZATION DEFAULT",
		"CREATE SCHEMA IF NOT EXISTS s AUTHORIZATION r CREATE TABLE t ( a int )",
		"CREATE DATABASE d WITH CONNECTION LIMIT = 5 OWNER = r TEMPLATE t",
		"CREATE TABLESPACE t OWNER r LOCATION 'x'",
		"CREATE ROLE r WITH LOGIN PASSWORD 'x' IN ROLE a , b ADMIN c , d VALID UNTIL 'y'",
		"ALTER TABLE ONLY s . t DROP CONSTRAINT IF EXISTS c CASCADE , VALIDATE CONSTRAINT c , ALTER CONSTRAINT c NOT DEFERRABLE",
		"ALTER TABLE t RENAME CONSTRAINT c TO d",
		"COMMENT ON CONSTRAINT c ON DOMAIN d IS NULL",
		"INSERT INTO t VALUES ( 1 ) ON CONFLICT ON CONSTRAINT c DO UPDATE SET a = 1",
		"SHOW TIME ZONE",
		"DROP TRIGGER IF EXISTS g ON s . t CASCADE",
		"ALTER INDEX IF EXISTS s . i ATTACH PARTITION j",
		"ALTER INDEX i SET ( fillfactor = 70 , x = 1 )",
		"ALTER TABLE t ENABLE ALWAYS TRIGGER g , OWNER TO CURRENT_USER , SET TABLESPACE x , SET ( toast.a = 1 )",
		"ALTER TABLE t ALTER COLUMN c SET ( n_distinct = 1 ) , ADD EXCLUDE USING gist ( a WITH && ) WITH ( buffering = on )",
		"GRANT a , b TO GROUP c , d WITH ADMIN OPTION GRANTED BY e",
		"REVOKE GRANT OPTION FOR SELECT ( a ) , UPDATE ON TABLE t FROM PUBLIC , r GRANTED BY e CASCADE",
		"ALTER DEFAULT PRIVILEGES FOR ROLE a , b IN SCHEMA s GRANT SELECT ON TABLES TO r",
		"REASSIGN OWNED BY a , b TO c",
		"DROP OWNED BY a , b CASCADE",
		"CREATE POLICY p ON t AS PERMISSIVE FOR ALL TO a , b USING ( x ) WITH CHECK ( y )",
		"REINDEX ( VERBOSE , TABLESPACE t ) INDEX CONCURRENTLY s . i",
		"COPY t ( a ) FROM PROGRAM 'x' WITH ( FORMAT csv , FORCE_NULL ( a , b ) , HEADER match )",
		"DROP DATABASE IF EXISTS d WITH ( FORCE )",
		"CREATE TABLE t ( a int , PRIMARY KEY ( a ) WITH ( fillfactor = 70 ) ) WITH ( toast.a = 1 ) TABLESPACE x",
		"CREATE TABLE t PARTITION OF p FOR VALUES WITH ( MODULUS 2 , REMAINDER 0 )",
		"CREATE UNIQUE INDEX i ON t USING btree ( a ) WITH ( fillfactor = 70 ) TABLESPACE x WHERE a > 0",
		"EXPLAIN ( ANALYZE , FORMAT json ) SELECT 1",
		"RESET SESSION AUTHORIZATION",
		"WITH RECURSIVE s ( f ) AS ( SELECT 1 ) SEARCH DEPTH FIRST BY f , g SET o CYCLE f SET c TO 1 DEFAULT 0 USING p SELECT 1",
	} {
		words := strings.Fields(s)
		for n := range len(words) + 1 {
			text := strings.Join(words[:n], " ") + " "
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%q: %v", text, r)
					}
				}()
				buf := []rune(text)
				tokens := Tokenize(buf, 0, len(buf)).Tokens
				SettingAt(tokens)
				DDLAt(tokens)
				OptionListAt(tokens)
				NamesType(tokens)
				ScopeAt(tokens, len(buf))
				for i := range tokens {
					OnTable(tokens[i:])
					OptionNames(tokens[i:])
				}
			}()
		}
	}
	// A role still to be named takes no parameter yet.
	buf := []rune("ALTER ROLE ")
	if s, ok := SettingAt(Tokenize(buf, 0, len(buf)).Tokens); ok {
		t.Errorf("ALTER ROLE: %+v", s)
	}
}
