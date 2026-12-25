//go:build windows

package vfs

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	advapi32          = windows.NewLazySystemDLL("advapi32.dll")
	procLogonUser     = advapi32.NewProc("LogonUserW")
	procImpersonateLO = advapi32.NewProc("ImpersonateLoggedOnUser")
)

// windows calls fn with the share opened by the SMB client of Windows,
// which can work with permissions. Only this thread signs in to the server
// with the account of the storage connection.
func (s *smbFs) windows(fn func(*localFs) error) error {
	c := s.cfg
	if c.Username == "" || (c.Port != 0 && c.Port != 445) || strings.ContainsAny(c.Host+c.Share, `\/`) {
		return errors.ErrUnsupported
	}
	runtime.LockOSThread()
	tok, err := networkLogon(c)
	if err != nil {
		runtime.UnlockOSThread()
		return err
	}
	defer tok.Close()
	if r, _, err := procImpersonateLO.Call(uintptr(tok)); r == 0 {
		runtime.UnlockOSThread()
		return fmt.Errorf("impersonate: %w", err)
	}
	defer func() {
		// When reverting fails the thread stays locked, so Go ends it
		// with the goroutine instead of reusing it.
		if windows.RevertToSelf() == nil {
			runtime.UnlockOSThread()
		}
	}()
	dir := `\\` + c.Host + `\` + c.Share + `\`
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return fn(&localFs{root: root, dir: dir, remote: true})
}

// networkLogon returns a token that is this process on this machine, but
// uses the given account on the network.
func networkLogon(c BackendConfig) (windows.Token, error) {
	const (
		logonNewCredentials = 9 // LOGON32_LOGON_NEW_CREDENTIALS
		providerWinNT50     = 3 // LOGON32_PROVIDER_WINNT50
	)
	domain := c.Domain
	if domain == "" && !strings.Contains(c.Username, "@") {
		domain = c.Host // an account of the file server itself
	}
	var p [3]*uint16
	for i, v := range []string{c.Username, domain, c.Password} {
		if i == 1 && v == "" {
			continue // name@domain: no separate domain
		}
		var err error
		if p[i], err = windows.UTF16PtrFromString(v); err != nil {
			return 0, err
		}
	}
	var tok windows.Token
	r, _, err := procLogonUser.Call(uintptr(unsafe.Pointer(p[0])), uintptr(unsafe.Pointer(p[1])), uintptr(unsafe.Pointer(p[2])),
		logonNewCredentials, providerWinNT50, uintptr(unsafe.Pointer(&tok)))
	runtime.KeepAlive(p)
	if r == 0 {
		return 0, fmt.Errorf("sign in to %s: %w", c.Host, err)
	}
	return tok, nil
}
