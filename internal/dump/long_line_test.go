package dump

import (
	"io"
	"strings"
	"testing"
)

// A line of megabytes — a failed statement pg_restore quotes — is cut, and
// what follows it is still read: a tool whose stderr is not read to its end
// blocks, and the run with it.
func TestReadVerboseReadsPastALongLine(t *testing.T) {
	r := strings.NewReader("pg_restore: error: could not execute query: ERROR:  no\n" +
		"Command was: SELECT '" + strings.Repeat("x", 3<<20) + "'\n" +
		"pg_restore: creating TABLE \"public.t\"\n" +
		"pg_restore: warning: errors ignored on restore: 1\n")
	var lines, warnings []string
	m := readVerbose(r, PgRestore, func(l string) { lines = append(lines, l) }, &warnings)
	if rest, _ := io.ReadAll(r); len(rest) != 0 {
		t.Errorf("%d bytes left unread", len(rest))
	}
	if len(lines) != 3 || lines[1] != `creating TABLE "public.t"` || m.ignored != 1 || len(warnings) != 1 {
		t.Errorf("lines %q, %d ignored, warnings %q", lines, m.ignored, warnings)
	}
}
