package tui

import (
	"github.com/radix29/pgms/internal/tui/sqlparse"
	"github.com/radix29/tuikit/controls/editor"
)

// completion_plpgsql.go is what a PL/pgSQL body adds to completion: the words
// its own statements take. sqlparse.PLStatement.Read tells where the cursor is
// and gives the SQL a statement runs, which completes as any other
// (completion_provider.go). A body's own names are not known here.

// plpgsqlStatementKeywords start a statement anywhere in a block. No
// transaction's BEGIN or SAVEPOINT, and nothing that would return rows to no
// one: the server refuses them in a body.
var plpgsqlStatementKeywords = []string{
	"IF", "CASE", "LOOP", "WHILE", "FOR", "FOREACH", "EXIT", "CONTINUE", "RETURN", "RETURN NEXT", "RETURN QUERY",
	"RAISE", "RAISE NOTICE", "RAISE EXCEPTION", "PERFORM", "EXECUTE", "OPEN", "FETCH", "MOVE", "CLOSE",
	"GET DIAGNOSTICS", "ASSERT", "NULL", "BEGIN", "DECLARE",
	"SELECT", "INSERT INTO", "UPDATE", "DELETE FROM", "WITH", "MERGE INTO", "CALL", "COMMIT", "ROLLBACK",
	"CREATE", "ALTER", "DROP", "TRUNCATE", "COMMENT ON", "GRANT", "REVOKE", "ANALYZE",
	"REFRESH MATERIALIZED VIEW", "SET", "RESET", "LOCK TABLE", "NOTIFY",
}

// plpgsqlBlockKeywords also start one directly inside a block of that kind.
var plpgsqlBlockKeywords = map[sqlparse.PLBlock][]string{
	sqlparse.PLBegin:    {"END", "EXCEPTION"},
	sqlparse.PLHandlers: {"END", "WHEN"},
	sqlparse.PLIf:       {"END IF", "ELSIF", "ELSE"},
	sqlparse.PLCase:     {"END CASE", "WHEN", "ELSE"},
	sqlparse.PLLoop:     {"END LOOP"},
}

// plpgsqlQueryKeywords start a query run by RETURN QUERY or a cursor.
var plpgsqlQueryKeywords = []string{"SELECT", "WITH", "VALUES", "TABLE", "EXECUTE"}

// plpgsqlPlaceKeywords are the words of the places that take no others, and
// those that lead the ones of an expression (PLReturn, PLLoopSource).
var plpgsqlPlaceKeywords = map[sqlparse.PLPlace][]string{
	sqlparse.PLQuery:         plpgsqlQueryKeywords,
	sqlparse.PLReturn:        {"QUERY", "NEXT"},
	sqlparse.PLLoopSource:    {"SELECT", "WITH", "EXECUTE", "REVERSE"},
	sqlparse.PLLoopVariable:  {"IN"},
	sqlparse.PLArrayVariable: {"IN ARRAY", "SLICE"},
	sqlparse.PLRaise:         {"NOTICE", "EXCEPTION", "WARNING", "INFO", "LOG", "DEBUG"},
	sqlparse.PLExit:          {"WHEN"},
	sqlparse.PLHandler:       {"OTHERS", "OR", "THEN"},
	sqlparse.PLEnd:           {"IF", "LOOP", "CASE"},
}

// plpgsqlItems is candidates in a PL/pgSQL body.
func (c *sqlCompletion) plpgsqlItems(pos *completionPosition, inv *completionInventory) []editor.CompletionItem {
	cur, place := pos.cur, pos.pl.Place
	var items []editor.CompletionItem
	if !cur.MemberAccess && !cur.AfterCast {
		switch place {
		case sqlparse.PLStart:
			switch pos.plBlock {
			case sqlparse.PLNoBlock:
				return c.keywordItems([]string{"DECLARE", "BEGIN"}, cur.Prefix, false)
			case sqlparse.PLDeclare:
				return c.keywordItems([]string{"BEGIN"}, cur.Prefix, false) // or a new name
			}
			items = c.keywordItems(plpgsqlBlockKeywords[pos.plBlock], cur.Prefix, false)
			return append(items, c.keywordItems(plpgsqlStatementKeywords, cur.Prefix, false)...)
		case sqlparse.PLType:
			if !inv.ready() {
				return c.loadingItems(inv)
			}
			return c.typeItems(inv, c.searchPath(inv), nil, cur.Prefix, pos.inQuote)
		case sqlparse.PLSQL:
			if pos.pl.Loop {
				afterRef := pos.scope.Clause == sqlparse.ClauseTable && afterReference(pos.before)
				items = c.keywordItems([]string{"LOOP"}, cur.Prefix, afterRef)
			}
		default:
			// EXIT and END are whole without what may follow them.
			all := place != sqlparse.PLExit && place != sqlparse.PLEnd && place != sqlparse.PLHandler
			items = c.keywordItems(plpgsqlPlaceKeywords[place], cur.Prefix, all)
		}
	}
	if pos.pl.Tokens == nil {
		return items
	}
	return append(items, c.sqlItems(pos, inv)...)
}
