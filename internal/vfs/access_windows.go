//go:build windows

package vfs

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// SetOwner implements AccessKeeper.
func (l *localFs) SetOwner(name, account string) error {
	sid, err := lookupAccount(account)
	if err != nil {
		return err
	}
	return l.withSecurity(name, windows.WRITE_OWNER, func(h windows.Handle) error {
		if err := windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, sid, nil, nil, nil); err != nil {
			return err
		}
		return inherit(h)
	})
}

// CopyAccess implements AccessKeeper.
func (l *localFs) CopyAccess(from, to string) (own bool, err error) {
	const info = windows.OWNER_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION
	var sd *windows.SECURITY_DESCRIPTOR
	err = l.withSecurity(from, 0, func(h windows.Handle) (err error) {
		sd, err = windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, info)
		return err
	})
	if err != nil {
		return false, err
	}
	old, _, err := sd.Owner()
	if err != nil {
		return false, err
	}
	apply := func(h windows.Handle) error {
		cur, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, info)
		if err != nil {
			return err
		}
		if o, _, err := cur.Owner(); err != nil || !o.Equals(old) {
			own = true
			err = windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, old, nil, nil, nil)
			// The permissions matter most: apply them either way.
			return errors.Join(err, applyDACL(h, sd))
		}
		return applyDACL(h, sd)
	}
	err = l.withSecurity(to, windows.WRITE_OWNER, apply)
	if errors.Is(err, fs.ErrPermission) {
		// Without the right to change the owner, keep the permissions.
		own, err = true, l.withSecurity(to, 0, func(h windows.Handle) error { return applyDACL(h, sd) })
	}
	return own, err
}

// moved refreshes inherited permissions after a move to another folder.
func (l *localFs) moved(o, n string) {
	if !changesFolder(o, n) {
		return
	}
	if err := l.inherit(n); err != nil {
		slog.Warn("could not apply the folder permissions to a moved item", "path", n, "err", err)
	}
}

// inherit gives an item the inherited permissions of the folder it is in.
func (l *localFs) inherit(n string) error {
	fi, err := l.root.Lstat(rel(n))
	if err != nil || fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return err // never follow a link to something that was not moved
	}
	return l.withSecurity(n, 0, inherit)
}

// withSecurity calls fn with a handle that may change the permissions of
// name. The file is opened through os.Root and the handle is derived from
// that one, so the path cannot be swapped for something outside the root.
func (l *localFs) withSecurity(name string, access uint32, fn func(windows.Handle) error) error {
	f, err := l.root.OpenFile(rel(name), os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	run := withRestorePrivilege
	if l.remote { // privileges are the file server's business
		run = func(fn func() error) error { return fn() }
	}
	return run(func() error {
		h, err := reopen(windows.Handle(f.Fd()), windows.READ_CONTROL|windows.WRITE_DAC|access)
		if err != nil {
			if st, ok := err.(windows.NTStatus); ok {
				err = st.Errno()
			}
			return &fs.PathError{Op: "permissions", Path: name, Err: err}
		}
		defer windows.CloseHandle(h)
		return fn(h)
	})
}

// reopen returns another handle to the same file or folder. An empty name
// relative to a handle is the object itself (ReOpenFile refuses folders).
func reopen(of windows.Handle, access uint32) (windows.Handle, error) {
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: of, ObjectName: &windows.NTUnicodeString{}}
	oa.Length = uint32(unsafe.Sizeof(oa))
	var h windows.Handle
	err := windows.NtCreateFile(&h, access|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, &oa, &windows.IO_STATUS_BLOCK{}, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN,
		windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_FOR_BACKUP_INTENT|windows.FILE_OPEN_REPARSE_POINT, 0, 0)
	return h, err
}

// inherit recalculates the inherited permissions of an object (and, for a
// folder, everything in it) from the folder it is in now.
func inherit(h windows.Handle) error {
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	if c, _, err := sd.Control(); err != nil || c&windows.SE_DACL_PROTECTED != 0 {
		return err // inheritance was turned off on purpose
	}
	return applyDACL(h, sd)
}

// applyDACL sets the permissions of sd on h. Entries sd inherited are left
// out: Windows adds those of the folder h is in.
func applyDACL(h windows.Handle, sd *windows.SECURITY_DESCRIPTOR) error {
	control, _, err := sd.Control()
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return err // no DACL (for example on FAT32): nothing to keep
	}
	const info = windows.DACL_SECURITY_INFORMATION
	if control&windows.SE_DACL_PROTECTED != 0 {
		return windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, info|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
	}
	before, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, info)
	if err != nil {
		return err
	}
	own, err := explicitACL(acl)
	if err != nil {
		return err
	}
	if err := windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, info|windows.UNPROTECTED_DACL_SECURITY_INFORMATION, nil, nil, own, nil); err != nil {
		return err
	}
	// A folder without inheritable entries would leave nobody with access.
	after, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, info)
	if err != nil {
		return err
	}
	if a, _, err := after.DACL(); err == nil && a != nil && a.AceCount == 0 {
		if old, _, err := before.DACL(); err == nil && old != nil {
			return windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, info, nil, nil, old, nil)
		}
	}
	return nil
}

// explicitACL returns acl without its inherited entries.
func explicitACL(acl *windows.ACL) (*windows.ACL, error) {
	const headerSize = int(unsafe.Sizeof(windows.ACL{}))
	size := headerSize
	var aces [][]byte
	for i := range uint32(acl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return nil, err
		}
		if ace.Header.AceFlags&windows.INHERITED_ACE != 0 {
			continue
		}
		b := unsafe.Slice((*byte)(unsafe.Pointer(ace)), int(ace.Header.AceSize))
		aces, size = append(aces, b), size+len(b)
	}
	buf := make([]uint32, (size+3)/4) // ACLs are DWORD aligned
	out := unsafe.Slice((*byte)(unsafe.Pointer(&buf[0])), size)
	copy(out, unsafe.Slice((*byte)(unsafe.Pointer(acl)), headerSize)) // revision
	*(*uint16)(unsafe.Pointer(&out[2])) = uint16(size)
	*(*uint16)(unsafe.Pointer(&out[4])) = uint16(len(aces))
	at := headerSize
	for _, b := range aces {
		at += copy(out[at:], b)
	}
	return (*windows.ACL)(unsafe.Pointer(&buf[0])), nil
}

// withRestorePrivilege runs fn on a thread that may assign files to other
// accounts. The privilege is enabled for this thread only: enabled for the
// whole process it would let every file operation bypass NTFS permissions.
func withRestorePrivilege(fn func() error) error {
	runtime.LockOSThread()
	if err := windows.ImpersonateSelf(windows.SecurityImpersonation); err != nil {
		runtime.UnlockOSThread()
		return err
	}
	defer func() {
		// When reverting fails the thread stays locked, so Go ends it
		// with the goroutine instead of reusing it.
		if windows.RevertToSelf() == nil {
			runtime.UnlockOSThread()
		}
	}()
	var tok windows.Token
	if err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, true, &tok); err != nil {
		return err
	}
	defer tok.Close()
	name, err := windows.UTF16PtrFromString("SeRestorePrivilege")
	if err != nil {
		return err
	}
	p := windows.Tokenprivileges{PrivilegeCount: 1}
	p.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
	if err := windows.LookupPrivilegeValue(nil, name, &p.Privileges[0].Luid); err != nil {
		return err
	}
	// An account without the privilege can still do what its own
	// permissions allow, so go on either way.
	_ = windows.AdjustTokenPrivileges(tok, false, &p, 0, nil, nil)
	return fn()
}

type accountEntry struct {
	sid   *windows.SID
	name  string
	err   error
	until time.Time
}

// accounts caches lookups: they can go to a domain controller.
var accounts sync.Map

func account(name string) accountEntry {
	key := strings.ToLower(strings.TrimSpace(name))
	if v, ok := accounts.Load(key); ok && time.Now().Before(v.(accountEntry).until) {
		return v.(accountEntry)
	}
	e := accountEntry{until: time.Now().Add(10 * time.Minute)}
	sid, _, typ, err := windows.LookupSID("", key)
	switch {
	case errors.Is(err, windows.ERROR_NONE_MAPPED):
		e.err = ErrNoAccount
	case err != nil:
		e.err, e.until = fmt.Errorf("looking up Windows account %s: %w", key, err), time.Now().Add(time.Minute)
	case typ != windows.SidTypeUser:
		e.err = ErrNoAccount // a group or computer
	default:
		e.sid = sid
		if n, d, _, err := sid.LookupAccount(""); err == nil {
			e.name = d + `\` + n
		} else {
			e.name = key
		}
	}
	accounts.Store(key, e)
	return e
}

func lookupAccount(name string) (*windows.SID, error) {
	e := account(name)
	return e.sid, e.err
}

// ResolveAccount checks a Windows account name and returns it as
// DOMAIN\name.
func ResolveAccount(name string) (string, error) {
	accounts.Delete(strings.ToLower(strings.TrimSpace(name)))
	e := account(name)
	return e.name, e.err
}
