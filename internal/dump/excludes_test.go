package dump

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
)

// The exclude patterns go to pg_dump as included ones: each that matches
// nothing is named, once, pg_dump run again without it; the run in which the
// rest match is stopped, not waited for; another failure is the error.
func TestUnmatchedExcludes(t *testing.T) {
	dir := t.TempDir()
	path := fakeTool(t, dir, PgDump, "18.7")
	// Matches everything but the patterns of "bad"; one that gets past them
	// "dumps" until it is interrupted.
	if err := os.WriteFile(path, []byte(`#!/bin/sh
echo run >> "$0.runs"
for a in "$@"; do
  case "$a" in
    --exclude*|--file*) echo "pg_dump: error: unexpected $a" >&2; exit 1;;
    --schema=bad*) echo "pg_dump: error: no matching schemas were found for pattern \"${a#*=}\"" >&2; exit 1;;
    --table=bad*) echo "pg_dump: error: no matching tables were found for pattern \"${a#*=}\"" >&2; exit 1;;
    --table=a.b.c.d) echo "pg_dump: error: improper qualified name (too many dotted names): a.b.c.d" >&2; exit 1;;
  esac
done
echo 'pg_dump: last built-in OID is 16383' >&2
echo 'pg_dump: reading extensions' >&2
exec sleep 20
`), 0o755); err != nil {
		t.Fatal(err)
	}
	c := &Client{Tool: PgDump, Path: path, Major: 18, Minor: 7}
	for _, tc := range []struct {
		o    DumpOptions
		want []string
		err  string
		runs int
	}{
		{DumpOptions{Tables: []string{"bad"}}, nil, "", 0},
		{DumpOptions{ExcludeTables: []string{"t*", " "}, ExcludeSchemas: []string{"s"}}, nil, "", 1},
		{DumpOptions{ExcludeSchemas: []string{"bad"}, ExcludeTables: []string{"ok", ` bad."X" `}, ExcludeTableData: []string{`bad."X"`, "bad2"}},
			[]string{"No schema matches the exclude pattern bad.", `No table matches the exclude pattern bad."X".`,
				"No table matches the exclude pattern bad2."}, "", 4},
		{DumpOptions{ExcludeTables: []string{"a.b.c.d"}}, nil, "improper qualified name", 1},
	} {
		os.Remove(path + ".runs")
		start := time.Now()
		got, err := c.UnmatchedExcludes(context.Background(), pgmo.ConnectionOptions{Service: "x"}, "db", tc.o)
		if !slices.Equal(got, tc.want) || (err == nil) != (tc.err == "") || (err != nil && !strings.Contains(err.Error(), tc.err)) {
			t.Errorf("%+v: %q, %v", tc.o, got, err)
		}
		b, _ := os.ReadFile(path + ".runs")
		if n := strings.Count(string(b), "run"); n != tc.runs {
			t.Errorf("%+v: %d runs, want %d", tc.o, n, tc.runs)
		}
		if tc.o.HasExcludes() != (tc.runs > 0) {
			t.Errorf("%+v: HasExcludes %v", tc.o, tc.o.HasExcludes())
		}
		if d := time.Since(start); d > 4*time.Second {
			t.Errorf("%+v: took %v, not stopped", tc.o, d)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.UnmatchedExcludes(ctx, pgmo.ConnectionOptions{Service: "x"}, "db",
		DumpOptions{ExcludeTables: []string{"t"}}); err != context.Canceled {
		t.Errorf("cancelled: %v", err)
	}
}
