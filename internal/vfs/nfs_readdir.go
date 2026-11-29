package vfs

import (
	"errors"
	"io/fs"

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
				out = append(out, &ent)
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
