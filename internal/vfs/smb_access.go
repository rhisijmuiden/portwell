package vfs

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"

	"github.com/hirochachacha/go-smb2"

	"github.com/rhisijmuiden/portwell/internal/store"
)

// moved gives a file or folder that came from another folder the inherited
// permissions of the one it is in now. The Windows client can recalculate
// them. Where that is not possible (Portwell on Linux, or an account that
// may not change permissions) the item is replaced by a copy, because
// everything that is created in a folder inherits from it.
func (s *smbFs) moved(name string) {
	err := s.windows(func(l *localFs) error { return l.inherit(name) })
	if err == nil {
		return
	}
	if !errors.Is(err, errors.ErrUnsupported) {
		slog.Info("cannot change permissions on the share, copying the moved item instead", "path", name, "err", err)
	}
	if err := s.recreate(name); err != nil {
		slog.Warn("could not apply the folder permissions to a moved item", "path", name, "err", err)
	}
}

// CopyAccess implements AccessKeeper.
func (s *smbFs) CopyAccess(from, to string) (own bool, err error) {
	err = s.windows(func(l *localFs) (err error) {
		own, err = l.CopyAccess(from, to)
		return err
	})
	return own, err
}

// SetOwner implements AccessKeeper. Files on a share belong to the account
// of the connection.
func (s *smbFs) SetOwner(string, string) error { return errors.ErrUnsupported }

// recreate replaces an item by a copy of itself. The original stays until
// the copy is complete.
func (s *smbFs) recreate(name string) error {
	name = Clean(name)
	tmp := path.Join(path.Dir(name), ".portwell-move-"+store.NewID())
	err := s.do(func(sh *smb2.Share) error { return smbCopy(sh, smbPath(name), smbPath(tmp)) })
	if err != nil {
		_ = s.RemoveAll(tmp)
		return err
	}
	old := tmp + "-old"
	return s.do(func(sh *smb2.Share) error {
		if err := sh.Rename(smbPath(name), smbPath(old)); err != nil {
			_ = sh.RemoveAll(smbPath(tmp))
			return err
		}
		if err := sh.Rename(smbPath(tmp), smbPath(name)); err != nil {
			return errors.Join(err, sh.Rename(smbPath(old), smbPath(name)), sh.RemoveAll(smbPath(tmp)))
		}
		return sh.RemoveAll(smbPath(old))
	})
}

// smbCopy copies a file or folder within the share, with its dates.
func smbCopy(sh *smb2.Share, src, dst string) error {
	fi, err := sh.Lstat(src)
	if err != nil {
		return err
	}
	switch {
	case fi.IsDir():
		if err := sh.Mkdir(dst, 0o755); err != nil {
			return err
		}
		ents, err := sh.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range ents {
			if err := smbCopy(sh, src+"/"+e.Name(), dst+"/"+e.Name()); err != nil {
				return err
			}
		}
	case !fi.Mode().IsRegular():
		return fmt.Errorf("%s is a link", src)
	default:
		if err := smbCopyFile(sh, src, dst, fi.Size()); err != nil {
			return err
		}
	}
	return sh.Chtimes(dst, fi.ModTime(), fi.ModTime())
}

func smbCopyFile(sh *smb2.Share, src, dst string, size int64) error {
	in, err := sh.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := sh.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	n, err := smbFile{in}.WriteTo(out)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n != size {
		err = io.ErrShortWrite // changed while copying
	}
	return err
}
