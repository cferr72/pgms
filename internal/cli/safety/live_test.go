//go:build livedb

// Live check that callPlaces' statements are PostgreSQL the server parses, so
// a place the call scan covers is one that exists.
package safety

import (
	"context"
	"errors"
	"flag"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// livedb is a libpq connection string naming a lab cluster by service
// (docs/verification.md § Credentials in tests): -livedb 'service=pg18'.
var livedb = flag.String("livedb", "", "libpq connection string of a live cluster (service=NAME)")

// TestLiveCallPlaces only prepares: nothing runs. The tables are not there and
// a utility statement is checked for syntax alone, so any error but a syntax
// error passes.
func TestLiveCallPlaces(t *testing.T) {
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, err := pgconn.Connect(ctx, *livedb)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	major, err := strconv.Atoi(strings.FieldsFunc(c.ParameterStatus("server_version"), func(r rune) bool { return r < '0' || r > '9' })[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range callPlaces {
		if major < tc.from || tc.before > 0 && major >= tc.before {
			continue
		}
		_, err := c.Prepare(ctx, "", place(tc.sql, "pg_catalog.pg_terminate_backend(1)"), nil)
		var pe *pgconn.PgError
		switch {
		case err == nil:
		case !errors.As(err, &pe):
			t.Fatal(err)
		case pe.Code == "42601":
			t.Errorf("%s: %s", tc.sql, pe.Message)
		default:
			t.Logf("%s: %s", tc.sql, pe.Message)
		}
	}
}
