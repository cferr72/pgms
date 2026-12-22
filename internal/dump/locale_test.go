package dump

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/radix29/pgmo"
)

func TestMessagesInC(t *testing.T) {
	for _, tc := range []struct{ env, want []string }{
		{[]string{"A=1"}, []string{"A=1", "LC_MESSAGES=C"}},
		{[]string{"LANG=it_IT.UTF-8", "LANGUAGE=it", "LC_MESSAGES=it_IT.UTF-8"}, []string{"LANG=it_IT.UTF-8", "LC_MESSAGES=C"}},
		{[]string{"LC_ALL=it_IT.UTF-8", "LC_CTYPE=C", "B=2"}, []string{"B=2", "LC_CTYPE=it_IT.UTF-8", "LC_MESSAGES=C"}},
		{[]string{"LC_ALL=", "LC_CTYPE=de_DE.UTF-8"}, []string{"LC_CTYPE=de_DE.UTF-8", "LC_MESSAGES=C"}},
	} {
		if got := messagesInC(slices.Clone(tc.env)); !slices.Equal(got, tc.want) {
			t.Errorf("%q: %q, want %q", tc.env, got, tc.want)
		}
	}
}

// A tool that translates its messages, as Debian's and macOS's do, is run so
// that it does not: its warnings and errors are read as in any other language.
func TestToolsRunUntranslated(t *testing.T) {
	t.Setenv("LC_ALL", "it_IT.UTF-8")
	t.Setenv("LANGUAGE", "it")
	path := fakeTool(t, t.TempDir(), PgDump, "18.7")
	if err := os.WriteFile(path, []byte(`#!/bin/sh
case "$1" in --version) echo 'pg_dump (PostgreSQL) 18.7'; exit 0;; esac
if [ "${LC_ALL:-$LC_MESSAGES}" = C ]; then
  echo 'pg_dump: warning: circular' >&2
else
  echo 'pg_dump: attenzione: circolari' >&2
fi
`), 0o755); err != nil {
		t.Fatal(err)
	}
	c := &Client{Tool: PgDump, Path: path, Major: 18, Minor: 7}
	res, err := c.Dump(context.Background(), pgmo.ConnectionOptions{Service: "x"}, 180000, "db",
		DumpOptions{Path: t.TempDir() + "/a.dump"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Warnings, []string{"circular"}) {
		t.Errorf("warnings %q", res.Warnings)
	}
}
