package vfs

import (
	"errors"
	"io/fs"
	"log/slog"
	"path"
	"strings"

	"github.com/spf13/afero"

	"github.com/rhisijmuiden/portwell/internal/store"
)

// AccessKeeper is implemented by backends that can keep the permissions of
// the storage intact when Portwell, which runs under its own service
// account, creates or replaces files for somebody else: NTFS on local
// folders and, for CopyAccess, SMB shares. Others return
// errors.ErrUnsupported.
type AccessKeeper interface {
	ownerSetter
	// CopyAccess gives to the owner and the permissions set directly on
	// from; inherited permissions keep coming from to's own folder. own is
	// true when from belonged to an account other than the one the service
	// creates files with.
	CopyAccess(from, to string) (own bool, err error)
}

// ownerSetter is also implemented by the wrappers around a backend.
type ownerSetter interface {
	// SetOwner makes a Windows account the owner of a file or folder and
	// recalculates the permissions it inherits, so entries for CREATOR
	// OWNER apply to that account instead of the service account.
	SetOwner(name, account string) error
}

// SetOwner sets the owner on file systems that support it.
func SetOwner(fsys afero.Fs, name, account string) error {
	if k, ok := fsys.(ownerSetter); ok {
		return k.SetOwner(name, account)
	}
	return errors.ErrUnsupported
}

// CopyAccess copies owner and permissions on file systems that support it.
func CopyAccess(fsys afero.Fs, from, to string) (own bool, err error) {
	if k, ok := fsys.(AccessKeeper); ok {
		return k.CopyAccess(from, to)
	}
	return false, errors.ErrUnsupported
}

func (s *subFs) SetOwner(n, a string) error { return SetOwner(s.fs, s.p(n), a) }

func (s *subFs) CopyAccess(o, n string) (bool, error) { return CopyAccess(s.fs, s.p(o), s.p(n)) }

func (r *rootedBackend) SetOwner(n, a string) error { return SetOwner(r.Fs, n, a) }

func (r *rootedBackend) CopyAccess(o, n string) (bool, error) { return CopyAccess(r.Fs, o, n) }
func (l *lazyFs) CopyAccess(o, n string) (own bool, err error) {
	err = l.call(func(b Backend) error { own, err = CopyAccess(b, o, n); return err })
	return own, err
}

func (l *lazyFs) SetOwner(n, a string) error {
	return l.call(func(b Backend) error { return SetOwner(b, n, a) })
}

func (e *ensureDirFs) SetOwner(n, a string) error { return SetOwner(e.Fs, n, a) }

func (r *reservedFs) SetOwner(n, a string) error {
	if err := r.check("chown", n); err != nil {
		return err
	}
	return SetOwner(r.Fs, n, a)
}

// changesFolder reports whether a move needs the permissions of the new
// folder. NTFS keeps the inherited entries of the old folder, which locks
// people out who only have access to the new one. Files going into
// ReservedDir keep theirs, so they come back unchanged.
func changesFolder(o, n string) bool {
	o, n = Clean(o), Clean(n)
	if strings.Contains(n+"/", ReservedDir+"/") { // n may include the backend's root folder
		return false
	}
	return !strings.EqualFold(path.Dir(o), path.Dir(n))
}

// owner is the Windows account that should own what a user creates. An
// administrator can set it; for Microsoft 365 users the sign-in address is
// tried, which works when it is also their Active Directory sign-in name.
func owner(u *store.User) (account string, explicit bool) {
	switch {
	case u == nil:
		return "", false
	case u.WindowsAccount != "":
		return u.WindowsAccount, true
	case u.Source == "entra":
		return u.Username, false
	}
	return "", false
}

// own hands a file or folder that was just created to the user's Windows
// account. The upload itself succeeded, so problems are only logged.
func (u *UserFs) own(m *Mount, rest string) { Own(m, rest, u.user) }

// Own hands a new file or folder at rest in a mount to the Windows account
// of user, when there is one.
func Own(m *Mount, rest string, user *store.User) {
	account, explicit := owner(user)
	if account == "" {
		return
	}
	err := SetOwner(m.Fs, rest, account)
	if err == nil || errors.Is(err, errors.ErrUnsupported) || (!explicit && errors.Is(err, ErrNoAccount)) {
		return
	}
	slog.Warn("could not set the owner of a new file", "path", path.Join("/", m.Name, rest), "account", account, "err", err)
}

// missingDirs lists the folders MkdirAll would create, outermost first.
func missingDirs(fsys afero.Fs, dir string) []string {
	var out []string
	for d := Clean(dir); d != "/"; d = path.Dir(d) {
		if _, err := fsys.Stat(d); !errors.Is(err, fs.ErrNotExist) {
			break
		}
		out = append([]string{d}, out...)
	}
	return out
}

// ErrNoAccount is returned when a Windows account does not exist.
var ErrNoAccount = errors.New("this Windows account was not found on the server")
