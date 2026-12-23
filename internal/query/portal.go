package query

import (
	"context"
	"math"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
	"github.com/jackc/pgx/v5/pgproto3"
)

// portal.go is Max fetch rows inside a transaction block: a cancel would fail
// the block, so there the server is asked for no more rows than the cap (and
// one, which says that there were more) by Execute's row limit.

// execCapped is PgConn.ExecParams with a limit of maxRows+1 rows, text
// results. A set that has more ends with an empty command tag and no error,
// its portal closed. done is called once the reader is closed.
//
// pgconn sends no row limit of its own. What it buffers goes out in order,
// though, so the statement's messages are queued first and an empty query is
// run through ExecParams behind them: its reader reads the statement's
// description, rows and tag as its own, passes over PortalSuspended, and
// skips the rest up to ReadyForQuery. After a suspended portal it is the empty
// query that ends the set, and its Bind that closes the portal. An empty query
// does nothing, and the server skips it after an error.
//
// The queued messages must go out in this call, or they would run ahead of the
// session's next statement. ExecParams returns without sending when its context
// has ended, so it is given one that never does, and ctx is watched here, by
// the handler the connection's own watcher uses (pgmo's UseCancelRequests).
func (s *Session) execCapped(ctx context.Context, sql string, values [][]byte, oids []uint32, maxRows int) (rr *pgconn.ResultReader, done func()) {
	pc := s.conn.PgConn()
	if ctx.Err() != nil || pc.IsClosed() {
		return pc.ExecParams(ctx, sql, values, oids, nil, nil), func() {} // sends nothing, and says why
	}
	w := ctxwatch.NewContextWatcher(s.conn.Config().BuildContextWatcherHandler(pc))
	w.Watch(ctx)
	f := pc.Frontend()
	f.SendParse(&pgproto3.Parse{Query: sql, ParameterOIDs: oids})
	f.SendBind(&pgproto3.Bind{Parameters: values})
	f.SendDescribe(&pgproto3.Describe{ObjectType: 'P'})
	f.SendExecute(&pgproto3.Execute{MaxRows: uint32(min(maxRows, math.MaxInt32-1)) + 1})
	return pc.ExecParams(context.WithoutCancel(ctx), "", nil, nil, nil, nil), w.Unwatch
}
