package vfs

import (
	"errors"
	"io/fs"
	"path"

	"github.com/willscott/go-nfs-client/nfs"
	"github.com/willscott/go-nfs-client/nfs/rpc"
	"github.com/willscott/go-nfs-client/nfs/xdr"
)

// nfsReadDir lists a directory with READDIRPLUS. It replaces the client
// library's ReadDirPlus, which loops forever on servers that do not return
// "." in listings. Based on go-nfs-client (BSD-2-Clause).
func nfsReadDir(t *nfs.Target, auth rpc.Auth, dir string) ([]fs.FileInfo, error) {
	_, fh, err := t.Lookup(dir)
	if err != nil {
		return nil, err
	}
	type args struct {
		rpc.Header
		FH         []byte
		Cookie     uint64
		CookieVerf uint64
		DirCount   uint32
		MaxCount   uint32
	}
	type entry struct {
		IsSet bool          `xdr:"union"`
		Entry nfs.EntryPlus `xdr:"unioncase=1"`
	}
	type listOK struct {
		DirAttrs   nfs.PostOpAttr
		CookieVerf uint64
	}
	var (
		out          []fs.FileInfo
		cookie, verf uint64
	)
	for round := 0; round < 100000; round++ {
		res, err := t.Call(&args{
			Header: rpc.Header{Rpcvers: 2, Prog: nfs.Nfs3Prog, Vers: nfs.Nfs3Vers, Proc: nfs.NFSProc3ReadDirPlus, Cred: auth, Verf: rpc.AuthNull},
			FH:     fh, Cookie: cookie, CookieVerf: verf, DirCount: 8192, MaxCount: 65536,
		})
		if err != nil {
			return nil, err
		}
		status, err := xdr.ReadUint32(res)
		if err != nil {
			return nil, err
		}
		if err := nfs.NFS3Error(status); err != nil {
			return nil, err
		}
		var ok listOK
		if err := xdr.Read(res, &ok); err != nil {
			return nil, err
		}
		n := 0
		for {
			var e entry
			if err := xdr.Read(res, &e); err != nil {
				return nil, err
			}
			if !e.IsSet {
				break
			}
			n++
			cookie = e.Entry.Cookie
			if e.Entry.FileName != "." && e.Entry.FileName != ".." {
				ent := e.Entry
				fi, err := nfsEntryInfo(t, dir, &ent)
				if err != nil {
					return nil, err
				}
				out = append(out, fi)
			}
		}
		var eof bool
		if err := xdr.Read(res, &eof); err != nil {
			return nil, err
		}
		if eof {
			return out, nil
		}
		if n == 0 {
			return nil, errors.New("nfs: server returned an empty page without end of directory")
		}
		verf = ok.CookieVerf
	}
	return nil, errors.New("nfs: directory listing did not end")
}

// nfsEntryInfo completes a listing entry: servers may leave out the
// attributes, and links and devices must not look like ordinary files.
func nfsEntryInfo(t *nfs.Target, dir string, e *nfs.EntryPlus) (fs.FileInfo, error) {
	attr := &e.Attr.Attr
	if !e.Attr.IsSet {
		fi, _, err := t.Lookup(path.Join(dir, e.FileName))
		if errors.Is(err, fs.ErrNotExist) {
			return &info{name: e.FileName, mode: fs.ModeIrregular}, nil // removed meanwhile
		}
		if err != nil {
			return nil, err
		}
		a, ok := fi.(*nfs.Fattr)
		if !ok {
			return withName(fi, e.FileName), nil
		}
		attr = a
	}
	mode := fs.FileMode(attr.FileMode) & fs.ModePerm
	switch attr.Type {
	case nfs.NF3Reg:
	case nfs.NF3Dir:
		mode |= fs.ModeDir
	case nfs.NF3Lnk:
		mode |= fs.ModeSymlink
	default:
		mode |= fs.ModeIrregular
	}
	return &info{name: e.FileName, size: attr.Size(), mode: mode, mtime: attr.ModTime()}, nil
}
