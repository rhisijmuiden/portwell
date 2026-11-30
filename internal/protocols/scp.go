package protocols

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// Legacy SCP protocol (scp -O, WinSCP in SCP mode). Recent OpenSSH clients
// use SFTP for scp automatically.

type scpOpts struct {
	sink, source, recursive, preserve, targetDir bool
	paths                                        []string
}

func parseSCP(cmd string) (scpOpts, error) {
	var o scpOpts
	fields := shellWords(cmd)
	for i := 1; i < len(fields); i++ {
		a := fields[i]
		if a == "--" {
			o.paths = append(o.paths, fields[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			for _, c := range a[1:] {
				switch c {
				case 't':
					o.sink = true
				case 'f':
					o.source = true
				case 'r':
					o.recursive = true
				case 'p':
					o.preserve = true
				case 'd':
					o.targetDir = true
				case 'v', 'q':
				default:
					return o, fmt.Errorf("unsupported scp option -%c", c)
				}
			}
			continue
		}
		o.paths = append(o.paths, a)
	}
	if o.sink == o.source || len(o.paths) == 0 {
		return o, errors.New("invalid scp command")
	}
	return o, nil
}

// shellWords splits a command line the way a POSIX shell does for plain
// words, single quotes, double quotes and backslash escapes, so quoted
// paths (with spaces) from scp clients and backup tools arrive intact.
func shellWords(s string) []string {
	var out []string
	var cur strings.Builder
	inWord := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'':
			inWord = true
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				cur.WriteString(s[i+1:])
				i = len(s)
				continue
			}
			cur.WriteString(s[i+1 : i+1+j])
			i += j + 1
		case c == '"':
			inWord = true
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("\"\\$`", s[i+1]) >= 0 {
					i++
				}
				cur.WriteByte(s[i])
			}
		case c == '\\' && i+1 < len(s):
			inWord = true
			i++
			cur.WriteByte(s[i])
		case c == ' ' || c == '\t' || c == '\n':
			if inWord {
				out = append(out, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			inWord = true
			cur.WriteByte(c)
		}
	}
	if inWord {
		out = append(out, cur.String())
	}
	return out
}

type scpConn struct {
	r  *bufio.Reader
	w  io.Writer
	fs *vfs.UserFs
}

func (c *scpConn) ack() error {
	_, err := c.w.Write([]byte{0})
	return err
}

func (c *scpConn) fail(msg string) {
	fmt.Fprintf(c.w, "\x02%s\n", strings.ReplaceAll(msg, "\n", " "))
}

func (c *scpConn) warn(msg string) {
	fmt.Fprintf(c.w, "\x01%s\n", strings.ReplaceAll(msg, "\n", " "))
}

func (c *scpConn) readAck() error {
	b, err := c.r.ReadByte()
	if err != nil {
		return err
	}
	if b == 0 {
		return nil
	}
	line, _ := c.r.ReadString('\n')
	return errors.New(strings.TrimSpace(line))
}

func (s *sshServer) runSCP(ctx context.Context, conn *ssh.ServerConn, userID string, ch ssh.Channel, cmd string) uint32 {
	o, err := parseSCP(cmd)
	if err != nil {
		fmt.Fprintf(ch, "\x02%s\n", err)
		return 1
	}
	sess, err := s.open(ctx, conn, userID, "scp")
	if err != nil {
		fmt.Fprintf(ch, "\x02%s\n", err)
		return 1
	}
	defer sess.Close(s.deps)
	c := &scpConn{r: bufio.NewReader(ch), w: ch, fs: sess.Fs}
	if o.sink {
		err = c.sink(o)
	} else {
		err = c.source(o)
	}
	if err != nil {
		s.deps.Log.Debug("scp failed", "user", sess.User.Username, "err", err)
		return 1
	}
	return 0
}

// sink receives files from the client (scp local remote:dir).
func (c *scpConn) sink(o scpOpts) error {
	target := vfs.Clean(o.paths[0])
	fi, err := c.fs.Stat(target)
	isDir := err == nil && fi.IsDir()
	if o.targetDir && !isDir {
		c.fail(target + ": not a directory")
		return errors.New("target is not a directory")
	}
	dir := target
	if !isDir {
		dir = path.Dir(target)
	}
	if err := c.ack(); err != nil {
		return err
	}
	var mtime, atime time.Time
	depth := 0
	for {
		line, err := c.r.ReadString('\n')
		if err == io.EOF && line == "" {
			return nil
		}
		if err != nil {
			return err
		}
		line = strings.TrimSuffix(line, "\n")
		if line == "" {
			continue
		}
		switch line[0] {
		case 'T':
			var m, a int64
			var mu, au int64
			if _, err := fmt.Sscanf(line[1:], "%d %d %d %d", &m, &mu, &a, &au); err != nil {
				c.fail("bad time line")
				return err
			}
			mtime, atime = time.Unix(m, 0), time.Unix(a, 0)
			c.ack()
		case 'C', 'D':
			mode, size, name, err := parseHeader(line)
			if err != nil || strings.ContainsAny(name, "/\\") || name == ".." || name == "." {
				c.fail("invalid file header")
				return fmt.Errorf("bad header %q", line)
			}
			dest := path.Join(dir, name)
			if !isDir && depth == 0 {
				dest = target
			}
			if line[0] == 'D' {
				if !o.recursive {
					c.fail("received a directory without -r")
					return errors.New("directory without -r")
				}
				if fi, err := c.fs.Stat(dest); err != nil {
					if err := c.fs.Mkdir(dest, mode); err != nil {
						c.fail(err.Error())
						return err
					}
				} else if !fi.IsDir() {
					c.fail(dest + ": not a directory")
					return errors.New("not a directory")
				}
				dir, depth, isDir = dest, depth+1, true
				c.ack()
				continue
			}
			if err := c.receiveFile(dest, size); err != nil {
				return err
			}
			if !mtime.IsZero() {
				_ = c.fs.Chtimes(dest, atime, mtime)
				mtime = time.Time{}
			}
		case 'E':
			if depth == 0 {
				c.fail("unexpected end of directory")
				return errors.New("unbalanced E")
			}
			dir, depth = path.Dir(dir), depth-1
			c.ack()
		case 0x01, 0x02:
			return errors.New(strings.TrimSpace(line[1:]))
		default:
			c.fail("protocol error")
			return fmt.Errorf("unexpected scp line %q", line)
		}
	}
}

func parseHeader(line string) (fs.FileMode, int64, string, error) {
	parts := strings.SplitN(line[1:], " ", 3)
	if len(parts) != 3 {
		return 0, 0, "", errors.New("short header")
	}
	m, err := strconv.ParseUint(parts[0], 8, 32)
	if err != nil {
		return 0, 0, "", err
	}
	size, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || size < 0 {
		return 0, 0, "", errors.New("bad size")
	}
	return fs.FileMode(m).Perm(), size, parts[2], nil
}

func (c *scpConn) receiveFile(dest string, size int64) error {
	f, err := c.fs.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		c.fail(err.Error())
		// Drain the data so the client sees the error cleanly.
		io.CopyN(io.Discard, c.r, size+1)
		return err
	}
	c.ack()
	_, err = io.CopyN(f, c.r, size)
	cerr := f.Close()
	if err != nil {
		return err
	}
	if err := c.readAck(); err != nil {
		return err
	}
	if cerr != nil {
		c.fail(cerr.Error())
		return cerr
	}
	return c.ack()
}

// source sends files to the client (scp remote:file local).
func (c *scpConn) source(o scpOpts) error {
	if err := c.readAck(); err != nil {
		return err
	}
	for _, p := range o.paths {
		matches, err := c.glob(vfs.Clean(p))
		if err != nil || len(matches) == 0 {
			c.warn(p + ": No such file or directory")
			continue
		}
		for _, m := range matches {
			if err := c.send(m, o); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *scpConn) glob(p string) ([]string, error) {
	if !strings.ContainsAny(path.Base(p), "*?[") {
		return []string{p}, nil
	}
	ents, err := c.fs.ReadDir(path.Dir(p))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		if ok, _ := path.Match(path.Base(p), e.Name()); ok {
			out = append(out, path.Join(path.Dir(p), e.Name()))
		}
	}
	return out, nil
}

func (c *scpConn) send(p string, o scpOpts) error {
	fi, err := c.fs.Stat(p)
	if err != nil {
		c.warn(p + ": " + err.Error())
		return nil
	}
	name := path.Base(p)
	if p == "/" {
		name = "portwell"
	}
	if o.preserve {
		fmt.Fprintf(c.w, "T%d 0 %d 0\n", fi.ModTime().Unix(), fi.ModTime().Unix())
		if err := c.readAck(); err != nil {
			return err
		}
	}
	if fi.IsDir() {
		if !o.recursive {
			c.warn(p + ": not a regular file")
			return nil
		}
		fmt.Fprintf(c.w, "D%04o 0 %s\n", fi.Mode().Perm()|0o700, name)
		if err := c.readAck(); err != nil {
			return err
		}
		ents, err := c.fs.ReadDir(p)
		if err != nil {
			c.warn(p + ": " + err.Error())
		}
		for _, e := range ents {
			if err := c.send(path.Join(p, e.Name()), o); err != nil {
				return err
			}
		}
		fmt.Fprint(c.w, "E\n")
		return c.readAck()
	}
	f, err := c.fs.Open(p)
	if err != nil {
		c.warn(p + ": " + err.Error())
		return nil
	}
	defer f.Close()
	mode := fi.Mode().Perm()
	if mode == 0 {
		mode = 0o644
	}
	fmt.Fprintf(c.w, "C%04o %d %s\n", mode, fi.Size(), name)
	if err := c.readAck(); err != nil {
		return err
	}
	if _, err := io.CopyN(c.w, f, fi.Size()); err != nil {
		return err
	}
	if err := c.ack(); err != nil {
		return err
	}
	return c.readAck()
}
