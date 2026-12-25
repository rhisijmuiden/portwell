package vfs

import (
	"bytes"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/jlaffaye/ftp"
)

// The FTP library trusts the server: a reply it does not expect can make it
// panic, and it reads replies and folder listings of any size into memory
// without a time limit. ftpConn keeps it within bounds, because the server
// can be one that a user entered.

const (
	ftpIdle      = 2 * time.Minute  // silence before a connection counts as lost
	ftpSignIn    = 45 * time.Second // connecting and signing in together
	ftpReplySize = 64 << 10         // replies to one operation, in bytes
	ftpLineSize  = 160              // average length of a line in a listing
	// defaultMaxListing is the number of entries read from one folder.
	defaultMaxListing = 1_000_000
)

var (
	errListing   = errors.New("the server sent a folder listing without end, or with more items than allowed")
	errReplySize = errors.New("ftp: the server sent an answer that is too long")
	errFTPReply  = errors.New("ftp: the server sent an answer that makes no sense")
)

// ftpConn is a connection to an FTP server with everything opened for it.
type ftpConn struct {
	*ftp.ServerConn

	mu      sync.Mutex
	wires   map[*ftpWire]bool
	closed  bool
	replies int       // bytes the current operation may still receive as replies
	listing int       // entries it may read, 0 = it reads a file
	until   time.Time // end of the sign-in
}

// begin starts an operation. listing is the most entries it may read when
// it lists a folder.
func (c *ftpConn) begin(listing int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.replies, c.listing = ftpReplySize, listing
	for w := range c.wires {
		w.set(time.Time{})
	}
}

// call runs fn, and turns a panic of the library into an error.
func (c *ftpConn) call(fn func() error) (err error) {
	defer func() {
		if v := recover(); v != nil {
			err = errFTPReply
		}
	}()
	return fn()
}

// kill closes everything at once; what still uses it gets an error.
func (c *ftpConn) kill() {
	c.mu.Lock()
	c.closed = true
	wires := c.wires
	c.wires = nil
	c.mu.Unlock()
	for w := range wires {
		w.Conn.Close()
	}
}

// quit says goodbye. The answer is not waited for.
func (c *ftpConn) quit() {
	if c.ServerConn != nil {
		c.begin(0)
		c.mu.Lock()
		c.until = time.Now().Add(5 * time.Second)
		c.mu.Unlock()
		_ = c.call(c.Quit)
	}
	c.kill()
}

func ftpDial(cfg BackendConfig, addr string, tlsCfg *tls.Config, d net.Dialer) (*ftpConn, error) {
	c := &ftpConn{wires: map[*ftpWire]bool{}, replies: ftpReplySize, until: time.Now().Add(ftpSignIn)}
	control := true
	opts := []ftp.DialOption{ftp.DialWithShutTimeout(10 * time.Second), ftp.DialWithDialFunc(func(network, address string) (net.Conn, error) {
		first := control
		control = false
		nc, err := d.Dial(network, address)
		if err != nil {
			return nil, err
		}
		w := &ftpWire{Conn: nc, c: c, control: first}
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			nc.Close()
			return nil, net.ErrClosed
		}
		c.wires[w] = true
		listing := c.listing
		c.mu.Unlock()
		var out net.Conn = w
		// The library itself switches the control connection to explicit
		// TLS; all other TLS is up to this function. The handshake comes
		// with the first read or write: some servers want it that way.
		if cfg.TLS == "implicit" || (cfg.TLS == "explicit" && !first) {
			out = tls.Client(w, tlsCfg)
		}
		if !first && listing > 0 {
			out = &ftpListing{Conn: out, lines: listing, bytes: int64(listing) * ftpLineSize}
		}
		return out, nil
	})}
	switch cfg.TLS {
	case "explicit":
		opts = append(opts, ftp.DialWithExplicitTLS(tlsCfg))
	case "implicit":
		opts = append(opts, ftp.DialWithTLS(tlsCfg))
	}
	err := c.call(func() (err error) { c.ServerConn, err = ftp.Dial(addr, opts...); return err })
	if err != nil {
		c.kill()
		return nil, fmt.Errorf("ftp: connect: %w", err)
	}
	user := cfg.Username
	if user == "" {
		user = "anonymous"
	}
	if err := c.call(func() error { return c.Login(user, cfg.Password) }); err != nil {
		c.quit()
		return nil, fmt.Errorf("ftp: sign in: %w", err)
	}
	c.mu.Lock()
	c.until = time.Time{}
	c.mu.Unlock()
	return c, nil
}

// ftpWire is one TCP connection of an ftpConn.
type ftpWire struct {
	net.Conn
	c       *ftpConn
	control bool

	mu    sync.Mutex
	until time.Time // set by the library
}

func (w *ftpWire) set(t time.Time) {
	w.mu.Lock()
	w.until = t
	w.mu.Unlock()
}

// deadline is when the next read or write has to be done.
func (w *ftpWire) deadline() time.Time {
	t := time.Now().Add(ftpIdle)
	w.c.mu.Lock()
	signIn := w.c.until
	w.c.mu.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, u := range []time.Time{signIn, w.until} {
		if !u.IsZero() && u.Before(t) {
			t = u
		}
	}
	return t
}

func (w *ftpWire) SetDeadline(t time.Time) error {
	w.set(t)
	return w.Conn.SetDeadline(t)
}

func (w *ftpWire) Read(p []byte) (int, error) {
	if err := w.SetReadDeadline(w.deadline()); err != nil {
		return 0, err
	}
	n, err := w.Conn.Read(p)
	if w.control && n > 0 {
		w.c.mu.Lock()
		w.c.replies -= n
		over := w.c.replies < 0
		w.c.mu.Unlock()
		if over {
			w.Conn.Close()
			return 0, errReplySize
		}
	}
	return n, err
}

func (w *ftpWire) Write(p []byte) (int, error) {
	// In parts, so a slow line does not count as silence.
	total := 0
	for {
		part := p[total:min(total+64<<10, len(p))]
		if err := w.SetWriteDeadline(w.deadline()); err != nil {
			return total, err
		}
		n, err := w.Conn.Write(part)
		total += n
		if err != nil || total == len(p) {
			return total, err
		}
	}
}

func (w *ftpWire) Close() error {
	w.c.mu.Lock()
	delete(w.c.wires, w)
	w.c.mu.Unlock()
	return w.Conn.Close()
}

// ftpListing is the data connection of a folder listing.
type ftpListing struct {
	net.Conn
	lines int
	bytes int64
}

func (l *ftpListing) Read(p []byte) (int, error) {
	n, err := l.Conn.Read(p)
	l.bytes -= int64(n)
	l.lines -= bytes.Count(p[:n], []byte{'\n'})
	if l.lines < 0 || l.bytes < 0 {
		return 0, errListing
	}
	return n, err
}
