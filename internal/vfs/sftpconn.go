package vfs

import (
	"encoding/binary"
	"io"
	"sync"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// openSFTP starts the SFTP subsystem. Everything the server sends goes
// through a sftpMeter, because the library reads folder listings of any
// size into memory.
func openSFTP(cl *ssh.Client) (*sftp.Client, *sftpMeter, error) {
	s, err := cl.NewSession()
	if err != nil {
		return nil, nil, err
	}
	in, err := s.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	out, err := s.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	stderr, err := s.StderrPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := s.RequestSubsystem("sftp"); err != nil {
		return nil, nil, err
	}
	go func() { _, _ = io.Copy(io.Discard, stderr) }()
	m := &sftpMeter{r: out}
	c, err := sftp.NewClientPipe(m, in, sftp.UseConcurrentWrites(true))
	return c, m, err
}

// sftpMeter follows the packets of an SFTP server and counts the items and
// bytes of folder listings. A server that sends too many is cut off.
type sftpMeter struct {
	r    io.Reader
	head [9]byte // length, type, request id (or version)
	have int
	left int // rest of the current packet
	item [4]byte
	cnt  int // bytes of the item count still to come, for a listing

	turn sync.Mutex // one listing at a time

	mu    sync.Mutex
	on    bool
	items int64
	bytes int64
}

const sftpName = 104 // SSH_FXP_NAME

// list runs fn, which lists one folder of at most limit items.
func (m *sftpMeter) list(limit int, fn func() error) error {
	m.turn.Lock()
	defer m.turn.Unlock()
	m.mu.Lock()
	m.on, m.items, m.bytes = true, int64(limit), int64(limit)*400
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.on = false
		m.mu.Unlock()
	}()
	return fn()
}

func (m *sftpMeter) charge(items, bytes int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.on {
		return nil // the target of a link; the packet size is limited
	}
	m.items -= items
	m.bytes -= bytes
	if m.items < 0 || m.bytes < 0 {
		return errListing
	}
	return nil
}

func (m *sftpMeter) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	for b := p[:n]; len(b) > 0; {
		switch {
		case m.have < len(m.head):
			k := copy(m.head[m.have:], b)
			// A packet can be shorter than the header.
			if m.have < 4 {
				k = min(k, 4-m.have)
			} else {
				k = min(k, m.left)
			}
			m.have += k
			b = b[k:]
			if m.have == 4 {
				m.left = int(binary.BigEndian.Uint32(m.head[:4]))
			} else if m.have > 4 {
				m.left -= k
			}
			if m.have > 4 && m.left == 0 {
				m.have = 0
			} else if m.have == 4 && m.left == 0 {
				m.have = 0
			} else if m.have == len(m.head) {
				m.cnt = 0
				if m.head[4] == sftpName {
					m.cnt = 4
					if cerr := m.charge(0, int64(m.left)); cerr != nil {
						return 0, cerr
					}
				}
			}
		case m.cnt > 0:
			k := min(copy(m.item[4-m.cnt:], b), m.left)
			m.cnt -= k
			m.left -= k
			b = b[k:]
			if m.cnt == 0 {
				if cerr := m.charge(int64(binary.BigEndian.Uint32(m.item[:])), 0); cerr != nil {
					return 0, cerr
				}
			}
			if m.left == 0 {
				m.have = 0
			}
		default:
			k := min(len(b), m.left)
			m.left -= k
			b = b[k:]
			if m.left == 0 {
				m.have = 0
			}
		}
	}
	return n, err
}
