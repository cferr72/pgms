package query

// plan.go is a query window's EXPLAIN: the Estimated Execution Plan
// (ExplainEstimated) and Include Actual Execution Plan (WithActualPlan) of
// gossms's query session, which SQL Server served with SET SHOWPLAN_XML and
// SET STATISTICS XML. PostgreSQL has EXPLAIN alone, and EXPLAIN ANALYZE
// returns the plan instead of the rows, so an actual plan is the run of the
// statement under EXPLAIN ANALYZE (docs/decisions.md § Query window plans).
//
// EXPLAIN goes to the session itself, never a pool: the statement may read
// the session's temporary tables, follow its search_path or sit in its open
// transaction. Each one runs in a transaction that is then rolled back — a
// block of its own on an idle session, a savepoint inside an open block —
// as pgmo's Database.Explain does: ANALYZE executes the statement, and the
// rollback is what makes the actual plan of an UPDATE safe to ask for. The
// savepoint also keeps a failed EXPLAIN from failing the user's block.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/sqltext"
)

// planMode is which plan a run captures.
type planMode int

const (
	planNone      planMode = iota // Execute: no plan
	planEstimated                 // ExplainEstimated: EXPLAIN, nothing runs
	planActual                    // WithActualPlan: EXPLAIN ANALYZE, rolled back
)

// WithActualPlan runs each statement EXPLAIN takes (Explainable) under
// EXPLAIN (ANALYZE, BUFFERS) in a transaction then rolled back, collecting
// its plan in Result.PlanJSON instead of its rows: what it changes is
// undone. The script's other statements run as Execute runs them, and keep
// their effects. A RowSink run (Results To File) ignores it.
func WithActualPlan() Option {
	return func(o *runOptions) { o.plan = planActual }
}

// ExplainEstimated plans each statement of script EXPLAIN takes, executing
// none of them, and returns the plans in Result.PlanJSON. A statement
// EXPLAIN cannot take is not run either; Messages says it was skipped. The
// first error stops the script, as Execute's does. Its notes and errors
// name the editor's lines as Execute's (WithOrigin).
func (s *Session) ExplainEstimated(ctx context.Context, script string, opts ...Option) *Result {
	return s.execute(ctx, script, nil, append(opts, func(o *runOptions) { o.plan = planEstimated }))
}

// explainSavepoint is the savepoint an EXPLAIN inside an open transaction
// block runs under.
const explainSavepoint = "pgms_explain"

// explainEndTimeout bounds the ROLLBACK after an EXPLAIN, sent even when
// the run was cancelled.
const explainEndTimeout = 30 * time.Second

// explainOptions are the EXPLAIN options for mode: TIMING and SUMMARY as
// EXPLAIN ANALYZE has them by default, and BUFFERS, which 18 adds to
// ANALYZE and every release can report (pgmo sends every option
// explicitly).
func explainOptions(mode planMode) pgmo.ExplainOptions {
	if mode == planActual {
		return pgmo.ExplainOptions{Analyze: true, Buffers: true, Timing: true, Summary: true}
	}
	return pgmo.ExplainOptions{}
}

// planDoc is one explained statement: EXPLAIN's document and the text.
type planDoc struct {
	json []byte
	text string
}

// explainStatement runs st under EXPLAIN in a transaction it rolls back,
// recording its plan on r. Its outcome is runStatement's: an error stops
// the script.
func (s *Session) explainStatement(r *run, st sqltext.Statement) stmtOutcome {
	res := r.res
	head, err := explainOptions(r.opts.plan).Prefix(s.version)
	if err != nil {
		res.addError(err.Error())
		return stmtFailed
	}
	pc := s.conn.PgConn()
	var begin, end []string
	switch TxStatus(pc.TxStatus()) {
	case TxIdle:
		begin, end = []string{"BEGIN"}, []string{"ROLLBACK"}
	case TxActive:
		begin = []string{"SAVEPOINT " + explainSavepoint}
		end = []string{"ROLLBACK TO SAVEPOINT " + explainSavepoint, "RELEASE SAVEPOINT " + explainSavepoint}
	}
	// A failed block (TxFailed) gets neither: the server refuses the
	// EXPLAIN as it refuses everything there, and says why.
	for _, stmt := range begin {
		if _, err := pc.Exec(r.ctx, stmt).ReadAll(); err != nil {
			res.Messages = append(res.Messages, statementError(r.ctx, err, st, r.opts.origin)...)
			return stmtFailed
		}
	}
	values, oids := paramArgs(r.opts.params)
	rr := pc.ExecParams(r.ctx, head+st.Text, values, oids, nil, nil)
	var doc []byte
	for rr.NextRow() {
		if vals := rr.Values(); len(vals) > 0 {
			doc = append(doc, vals[0]...)
		}
	}
	_, err = rr.Close()
	if len(end) > 0 {
		// Sent even after a cancel: the block must not outlive the EXPLAIN.
		ectx, cancel := context.WithTimeout(context.WithoutCancel(r.ctx), explainEndTimeout)
		for _, stmt := range end {
			if _, endErr := pc.Exec(ectx, stmt).ReadAll(); endErr != nil {
				if err == nil {
					err = endErr
				}
				break
			}
		}
		cancel()
	}
	if err != nil {
		res.Messages = append(res.Messages, statementError(r.ctx, shiftPosition(err, head), st, r.opts.origin)...)
		return stmtFailed
	}
	r.plans = append(r.plans, planDoc{json: doc, text: strings.TrimSpace(st.Text)})
	kw := FirstKeyword(st.Text)
	if kw == "(" {
		kw = "SELECT"
	}
	if r.opts.plan == planActual {
		res.addNote(fmt.Sprintf("Plan %d: %s executed under EXPLAIN ANALYZE and rolled back.", len(r.plans), kw))
	} else {
		res.addNote(fmt.Sprintf("Plan %d: %s planned, not executed.", len(r.plans), kw))
	}
	return stmtDone
}

// shiftPosition moves the position of the server's error err from the
// EXPLAIN it ran to the statement after head, so the caret and the
// editor's line are the statement's. An error placed in head itself has
// none.
func shiftPosition(err error, head string) error {
	pe, ok := errors.AsType[*pgconn.PgError](err)
	if !ok || pe.Position <= 0 {
		return err
	}
	shifted := *pe
	shifted.Position = max(pe.Position-int32(utf8.RuneCountInString(head)), 0)
	return &shifted
}

// skipNote is the Messages note for statement n of an estimated plan,
// which EXPLAIN cannot take.
func skipNote(n int, text string) string {
	kw := FirstKeyword(text)
	if kw == "" || kw == "(" {
		kw = "it"
	}
	return fmt.Sprintf("Statement %d (%s) was not planned: EXPLAIN takes SELECT, INSERT, UPDATE, DELETE, MERGE, VALUES, "+
		"EXECUTE, DECLARE and CREATE TABLE … AS. It did not run.", n, kw)
}

// mergePlans joins the run's EXPLAIN documents into one, each entry led by
// its "Query Text" as auto_explain writes it: one plan per statement, a
// document File > Save can write and the plan viewer reads back. Laid out
// as EXPLAIN lays out its own. nil for none.
func mergePlans(plans []planDoc) []byte {
	if len(plans) == 0 {
		return nil
	}
	var b bytes.Buffer
	b.WriteString("[")
	n := 0
	for _, p := range plans {
		var entries []json.RawMessage
		if err := json.Unmarshal(p.json, &entries); err != nil {
			continue // not EXPLAIN's: the viewer would refuse it anyway
		}
		for _, e := range entries {
			e = bytes.TrimSpace(e)
			if len(e) < 2 || e[0] != '{' {
				continue
			}
			if n > 0 {
				b.WriteString(",")
			}
			n++
			b.WriteString("\n  {\n    \"Query Text\": ")
			b.Write(jsonString(p.text))
			if rest := bytes.TrimSpace(e[1:]); len(rest) > 0 && rest[0] != '}' {
				b.WriteString(",")
			}
			b.Write(e[1:])
		}
	}
	b.WriteString("\n]")
	return b.Bytes()
}

// jsonString is s as a JSON string, HTML characters left as they are.
func jsonString(s string) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // a string always encodes
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// explainable are the first keywords of the statements EXPLAIN takes; WITH
// and TABLE start a SELECT, and CREATE is only CREATE TABLE … AS or CREATE
// MATERIALIZED VIEW … AS: a CREATE with no AS is not, and the rest
// (CREATE FUNCTION … AS) the server tells apart.
var explainable = map[string]bool{
	"SELECT": true, "INSERT": true, "UPDATE": true, "DELETE": true, "MERGE": true, "VALUES": true,
	"WITH": true, "TABLE": true, "EXECUTE": true, "DECLARE": true, "CREATE": true,
}

// Explainable reports whether EXPLAIN takes text, a statement: by its first
// keyword, as the server's grammar tells them apart.
func Explainable(text string) bool {
	kw := FirstKeyword(text)
	if kw == "CREATE" {
		return HasWord(text, "AS")
	}
	return kw == "(" || explainable[kw]
}

// writeKeywords are the statements whose purpose is to change data: under
// Include Actual Execution Plan they run and are rolled back.
var writeKeywords = []string{"INSERT", "UPDATE", "DELETE", "MERGE"}

// Writes reports whether text, a statement EXPLAIN takes, changes data: an
// INSERT, UPDATE, DELETE or MERGE (a WITH that holds one), a CREATE TABLE
// or MATERIALIZED VIEW … AS, a SELECT … INTO, or an EXECUTE, whose
// prepared statement may be any of them. A function a SELECT calls may
// write too, which the text does not tell.
func Writes(text string) bool {
	switch kw := FirstKeyword(text); kw {
	case "INSERT", "UPDATE", "DELETE", "MERGE", "CREATE", "EXECUTE":
		return true
	case "WITH":
		for _, w := range writeKeywords {
			if HasWord(text, w) {
				return true
			}
		}
		return HasWord(text, "INTO")
	case "SELECT", "(":
		return HasWord(text, "INTO")
	}
	return false
}

// FirstKeyword is text's first word, upper-cased, comments skipped; "(" for
// a parenthesised statement, "" for none.
func FirstKeyword(text string) string {
	for sp := range pgsql.Spans(text) {
		if sp.IsComment() {
			continue
		}
		if sp.Kind != pgsql.SpanCode {
			return ""
		}
		code := strings.TrimLeftFunc(text[sp.Start:sp.End], unicode.IsSpace)
		if code == "" {
			continue
		}
		if code[0] == '(' {
			return "("
		}
		end := strings.IndexFunc(code, func(r rune) bool { return !unicode.IsLetter(r) && r != '_' })
		if end < 0 {
			end = len(code)
		}
		return strings.ToUpper(code[:end])
	}
	return ""
}

// HasWord reports word (upper case) as a keyword of text's code, outside
// every literal, quoted identifier and comment.
func HasWord(text, word string) bool {
	for sp := range pgsql.Spans(text) {
		if sp.Kind != pgsql.SpanCode {
			continue
		}
		for f := range strings.FieldsFuncSeq(text[sp.Start:sp.End], func(r rune) bool {
			return !unicode.IsLetter(r) && r != '_'
		}) {
			if strings.EqualFold(f, word) {
				return true
			}
		}
	}
	return false
}
