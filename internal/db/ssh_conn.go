package db

// tunnelConn, the net.Conn of one channel through an SSH tunnel (ssh.go).

import (
	"bytes"
	"net"
	"os"
	"sync"
	"time"
)

// tunnelConn is a channel pgx can use as it does a TCP connection:
//
//   - RemoteAddr is the database address (x/crypto's is zero): pgx dials it
//     again, through the same DialFunc, for a cancel request.
//   - Deadlines work. x/crypto's channels refuse them, and pgx, which ignores
//     that error, ends a cancelled or timed-out read, and bounds its Close,
//     with nothing else. A read deadline that passes loses no data; a write
//     one leaves the connection unwritable, as what was sent is not known.
//   - It holds a reference on its sshTunnel until closed.
type tunnelConn struct {
	net.Conn
	remote  net.Addr
	done    <-chan struct{} // the SSH session's
	release func()

	closeOnce sync.Once
	closed    chan struct{}

	readMu  sync.Mutex
	chunks  chan tunnelChunk
	rest    []byte // of the last chunk, not yet read
	readErr error  // what ended the channel, once rest is read

	writeMu     sync.Mutex
	writeBroken bool

	readDeadline, writeDeadline connDeadline
}

type tunnelChunk struct {
	data []byte
	err  error
}

const tunnelReadBuffer = 32 << 10

func newTunnelConn(conn net.Conn, remote net.Addr, done <-chan struct{}, release func()) *tunnelConn {
	c := &tunnelConn{
		Conn: conn, remote: remote, done: done, release: release,
		closed: make(chan struct{}), chunks: make(chan tunnelChunk),
		readDeadline:  connDeadline{expired: make(chan struct{})},
		writeDeadline: connDeadline{expired: make(chan struct{})},
	}
	go c.pump()
	return c
}

// pump reads the channel for Read. Two buffers are enough: chunks is
// unbuffered, and Read takes a chunk only once it has copied the last out.
func (c *tunnelConn) pump() {
	var bufs [2][]byte
	bufs[0], bufs[1] = make([]byte, tunnelReadBuffer), make([]byte, tunnelReadBuffer)
	for i := 0; ; i ^= 1 {
		n, err := c.Conn.Read(bufs[i])
		select {
		case c.chunks <- tunnelChunk{bufs[i][:n], err}:
		case <-c.closed:
			return
		}
		if err != nil {
			return
		}
	}
}

// ended is why an operation cannot start: closed, or its deadline passed.
func (c *tunnelConn) ended(d *connDeadline) error {
	select {
	case <-c.closed:
		return net.ErrClosed
	default:
	}
	select {
	case <-d.wait():
		return os.ErrDeadlineExceeded
	default:
		return nil
	}
}

func (c *tunnelConn) Read(p []byte) (int, error) {
	c.readMu.Lock()
	defer c.readMu.Unlock()
	if err := c.ended(&c.readDeadline); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	for len(c.rest) == 0 {
		if c.readErr != nil {
			return 0, c.readErr
		}
		select {
		case chunk := <-c.chunks:
			c.rest, c.readErr = chunk.data, chunk.err
		case <-c.closed:
			return 0, net.ErrClosed
		case <-c.readDeadline.wait():
			return 0, os.ErrDeadlineExceeded
		}
	}
	n := copy(p, c.rest)
	c.rest = c.rest[n:]
	return n, nil
}

func (c *tunnelConn) Write(p []byte) (int, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := c.ended(&c.writeDeadline); err != nil {
		return 0, err
	}
	if c.writeBroken {
		return 0, os.ErrDeadlineExceeded
	}
	type result struct {
		n   int
		err error
	}
	written := make(chan result, 1)
	data := bytes.Clone(p) // the write can outlive this call
	go func() {
		n, err := c.Conn.Write(data)
		written <- result{n, err}
	}()
	select {
	case r := <-written:
		return r.n, r.err
	case <-c.closed:
		return 0, net.ErrClosed
	case <-c.writeDeadline.wait():
		c.writeBroken = true
		return 0, os.ErrDeadlineExceeded
	}
}

// Close does not wait for the channel's close message to be sent: a stalled
// SSH session would hold the caller, which can be the UI goroutine.
func (c *tunnelConn) Close() error {
	c.closeOnce.Do(func() {
		close(c.closed)
		go func() {
			_ = c.Conn.Close()
			c.release()
		}()
	})
	return nil
}

func (c *tunnelConn) RemoteAddr() net.Addr { return c.remote }

func (c *tunnelConn) SetDeadline(t time.Time) error {
	c.readDeadline.set(t)
	c.writeDeadline.set(t)
	return nil
}

func (c *tunnelConn) SetReadDeadline(t time.Time) error {
	c.readDeadline.set(t)
	return nil
}

func (c *tunnelConn) SetWriteDeadline(t time.Time) error {
	c.writeDeadline.set(t)
	return nil
}

// retired reports whether the SSH session under the channel has ended.
func (c *tunnelConn) retired() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// connDeadline is one deadline, as net.Pipe keeps its own: expired is closed
// once the deadline passes, and replaced when a later one is set after that.
type connDeadline struct {
	mu      sync.Mutex
	timer   *time.Timer
	expired chan struct{}
}

func (d *connDeadline) set(t time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.timer != nil && !d.timer.Stop() {
		<-d.expired // the timer fired: let it finish closing
	}
	d.timer = nil

	passed := false
	select {
	case <-d.expired:
		passed = true
	default:
	}
	if t.IsZero() || time.Until(t) > 0 {
		if passed {
			d.expired = make(chan struct{})
		}
		if !t.IsZero() {
			expired := d.expired
			d.timer = time.AfterFunc(time.Until(t), func() { close(expired) })
		}
		return
	}
	if !passed {
		close(d.expired)
	}
}

func (d *connDeadline) wait() <-chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.expired
}
