//go:build windows

package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

const (
	// Like the root of a data drive: users read, whoever creates a file
	// (CREATOR OWNER) has full control over it.
	sddlOwn = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1200a9;;;BU)(A;OICIIO;GA;;;CO)"
	// A folder that a team (here: Guests) may change.
	sddlTeam = "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;0x1301bf;;;BG)"
)

func setACL(t *testing.T, p, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	info := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION)
	if strings.HasPrefix(sddl, "D:P") {
		info |= windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	if err := windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, info, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
}

// acl returns the owner's SID and the permissions of p as SDDL.
func acl(t *testing.T, p string) (string, string) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	o, _, err := sd.Owner()
	if err != nil {
		t.Fatal(err)
	}
	s := sd.String()
	return o.String(), s[strings.Index(s, "D:"):]
}

func TestNTFSPermissions(t *testing.T) {
	account := os.Getenv("PORTWELL_TEST_ACCOUNT")
	if account == "" {
		t.Skip("PORTWELL_TEST_ACCOUNT is not set")
	}
	sid, _, _, err := windows.LookupSID("", account)
	if err != nil {
		t.Fatal(err)
	}
	user := sid.String()

	e := protectSetup(t)
	own, team := filepath.Join(e.root, "own"), filepath.Join(e.root, "team")
	for p, s := range map[string]string{own: sddlOwn, team: sddlTeam} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		setACL(t, p, s)
	}
	check := func(p, owner string, want, not []string) {
		t.Helper()
		o, d := acl(t, p)
		t.Logf("%s: owner %s %s", filepath.Base(p), o, d)
		if (owner == user) != (o == user) {
			t.Errorf("%s: owner is %s, want %q", p, o, owner)
		}
		for _, w := range want {
			if !strings.Contains(d, w) {
				t.Errorf("%s: %s is missing in %s", p, w, d)
			}
		}
		for _, w := range not {
			if strings.Contains(d, w) {
				t.Errorf("%s: %s should not be in %s", p, w, d)
			}
		}
	}
	up := func(p, body string, overwrite bool) {
		t.Helper()
		if code, b := e.upload(t, p, body, overwrite); code != http.StatusCreated {
			t.Fatalf("upload %s: %d %s", p, code, b)
		}
	}
	move := func(from, to string) {
		t.Helper()
		e.jan.do("POST", "/api/v1/files/move", map[string]any{"from": []string{from}, "to": to}, 200)
	}
	ownACE := ";ID;FA;;;" + user + ")"

	// Without a Windows account, files belong to the service.
	up("/Team/own/before.txt", "x", false)
	check(filepath.Join(own, "before.txt"), "", []string{";;;BU)"}, []string{user})

	in := map[string]any{"username": "jan", "email": "jan@example.com", "windowsAccount": "no-such-account"}
	e.admin.do("PUT", "/api/v1/users/"+e.janID, in, 400)
	in["windowsAccount"] = "Administrators"
	e.admin.do("PUT", "/api/v1/users/"+e.janID, in, 400)
	in["windowsAccount"] = account
	if v := e.admin.do("PUT", "/api/v1/users/"+e.janID, in, 200)["windowsAccount"].(string); !strings.HasSuffix(v, `\`+account) {
		t.Fatalf("account stored as %q", v)
	}

	// With one, the user owns uploads and CREATOR OWNER applies to them.
	up("/Team/own/song.txt", "one", false)
	up("/Team/own/a/b/deep.txt", "one", false)
	for _, p := range []string{"song.txt", "a", `a\b`, `a\b\deep.txt`} {
		check(filepath.Join(own, p), user, []string{user, ";;;BU)"}, nil)
	}
	check(filepath.Join(own, "song.txt"), user, []string{ownACE}, nil)

	// Replacing a file that belonged to the service hands it over.
	up("/Team/own/before.txt", "y", true)
	check(filepath.Join(own, "before.txt"), user, []string{ownACE}, nil)

	// A moved file or folder gets the permissions of its new folder.
	move("/Team/own/song.txt", "/Team/team")
	check(filepath.Join(team, "song.txt"), user, []string{";;;BG)"}, []string{";;;BU)", user})
	move("/Team/own/a", "/Team/team")
	check(filepath.Join(team, `a\b\deep.txt`), user, []string{";;;BG)"}, []string{";;;BU)", user})

	// Permissions set on a file itself survive replacing it, moving it and
	// a trip through the recycle bin.
	song := filepath.Join(team, "song.txt")
	setACL(t, song, "D:(A;;FR;;;NS)")
	check(song, user, []string{";;;NS)", ";;;BG)"}, nil)
	up("/Team/team/song.txt", "two", true)
	check(song, user, []string{";;;NS)", ";;;BG)"}, nil)
	e.jan.do("POST", "/api/v1/files/delete", map[string]any{"paths": []string{"/Team/team/song.txt"}}, 200)
	setACL(t, team, strings.Replace(sddlTeam, ";BG)", ";LS)", 1)) // changed meanwhile
	id := e.jan.do("GET", "/api/v1/files/trash", nil, 200)["items"].([]any)[0].(map[string]any)["id"].(string)
	e.jan.do("POST", "/api/v1/files/trash/restore", map[string]any{"ids": []string{id}}, 200)
	check(song, user, []string{";;;NS)", ";;;LS)"}, []string{";;;BG)"})
	move("/Team/team/song.txt", "/Team/own")
	check(filepath.Join(own, "song.txt"), user, []string{";;;NS)", ownACE, ";;;BU)"}, []string{";;;LS)"})

	// A file with inheritance turned off is left alone.
	up("/Team/own/secret.txt", "s", false)
	setACL(t, filepath.Join(own, "secret.txt"), "D:P(A;;FA;;;SY)(A;;FA;;;BA)")
	up("/Team/own/secret.txt", "s2", true)
	check(filepath.Join(own, "secret.txt"), user, []string{"D:P"}, []string{";;;BU)", user})
	move("/Team/own/secret.txt", "/Team/team")
	check(filepath.Join(team, "secret.txt"), user, []string{"D:P"}, []string{";;;LS)", user})

	// Copies belong to whoever made them.
	e.jan.do("POST", "/api/v1/files/copy", map[string]any{"from": []string{"/Team/team/a"}, "to": "/Team/own"}, 200)
	check(filepath.Join(own, `a\b\deep.txt`), user, []string{ownACE, ";;;BU)"}, []string{";;;BG)"})
}
