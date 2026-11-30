package safety

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// Clamd talks to a ClamAV daemon (clamd) over TCP or a Unix socket.
type Clamd struct {
	// Address is "host:port", "tcp://host:port" or "unix:///path/clamd.sock".
	Address string
	Timeout time.Duration
}

func (c Clamd) dial(ctx context.Context) (net.Conn, error) {
	network, addr := "tcp", strings.TrimSpace(c.Address)
	switch {
	case strings.HasPrefix(addr, "unix://"):
		network, addr = "unix", strings.TrimPrefix(addr, "unix://")
	case strings.HasPrefix(addr, "tcp://"):
		addr = strings.TrimPrefix(addr, "tcp://")
	case strings.HasPrefix(addr, "/"):
		network = "unix"
	}
	if addr == "" {
		return nil, errors.New("no clamd address set")
	}
	if network == "tcp" {
		if _, _, err := net.SplitHostPort(addr); err != nil {
			addr = net.JoinHostPort(addr, "3310")
		}
	}
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 2 * time.Minute
	}
	d := net.Dialer{Timeout: 5 * time.Second}
	conn, err := d.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	return conn, nil
}

func (c Clamd) command(ctx context.Context, cmd string) (string, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("z" + cmd + "\x00")); err != nil {
		return "", err
	}
	return readReply(conn)
}

func readReply(r io.Reader) (string, error) {
	line, err := bufio.NewReader(r).ReadString(0)
	if err != nil && !(errors.Is(err, io.EOF) && line != "") {
		return "", err
	}
	return strings.TrimSpace(strings.TrimRight(line, "\x00")), nil
}

// Ping checks that clamd answers and returns its version.
func (c Clamd) Ping(ctx context.Context) (string, error) {
	r, err := c.command(ctx, "PING")
	if err != nil {
		return "", err
	}
	if r != "PONG" {
		return "", fmt.Errorf("unexpected answer from clamd: %q", r)
	}
	v, err := c.command(ctx, "VERSION")
	if err != nil {
		return "", err
	}
	return v, nil
}

// ScanResult is the outcome of a scan.
type ScanResult struct {
	Infected  bool
	Signature string
}

// chunk is the size of each INSTREAM block.
const chunk = 64 << 10

// Scan streams r to clamd (INSTREAM) and reports what it found.
func (c Clamd) Scan(ctx context.Context, r io.Reader) (ScanResult, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return ScanResult{}, err
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("zINSTREAM\x00")); err != nil {
		return ScanResult{}, err
	}
	buf := make([]byte, chunk)
	var size [4]byte
	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			binary.BigEndian.PutUint32(size[:], uint32(n))
			if _, err := conn.Write(size[:]); err != nil {
				return c.earlyReply(conn, err)
			}
			if _, err := conn.Write(buf[:n]); err != nil {
				return c.earlyReply(conn, err)
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return ScanResult{}, rerr
		}
		if err := ctx.Err(); err != nil {
			return ScanResult{}, err
		}
	}
	if _, err := conn.Write([]byte{0, 0, 0, 0}); err != nil {
		return c.earlyReply(conn, err)
	}
	reply, err := readReply(conn)
	if err != nil {
		return ScanResult{}, err
	}
	return parseReply(reply)
}

// earlyReply reads clamd's answer when it closed the stream early (for
// example "INSTREAM size limit exceeded").
func (c Clamd) earlyReply(conn net.Conn, werr error) (ScanResult, error) {
	if reply, err := readReply(conn); err == nil && reply != "" {
		return parseReply(reply)
	}
	return ScanResult{}, werr
}

func parseReply(reply string) (ScanResult, error) {
	// "stream: OK", "stream: Eicar-Signature FOUND", "... ERROR"
	_, msg, _ := strings.Cut(reply, ": ")
	if msg == "" {
		msg = reply
	}
	switch {
	case msg == "OK":
		return ScanResult{}, nil
	case strings.HasSuffix(msg, " FOUND"):
		return ScanResult{Infected: true, Signature: strings.TrimSuffix(msg, " FOUND")}, nil
	case bytes.Contains([]byte(msg), []byte("size limit")):
		return ScanResult{}, errTooLarge
	default:
		return ScanResult{}, fmt.Errorf("clamd: %s", strings.TrimSuffix(msg, " ERROR"))
	}
}

var errTooLarge = errors.New("the file is larger than clamd's StreamMaxLength")
