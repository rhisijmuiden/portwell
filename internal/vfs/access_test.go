package vfs

import (
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/spf13/afero"

	"github.com/rhisijmuiden/portwell/internal/store"
)

// ownFs records who becomes the owner of what.
type ownFs struct {
	afero.Fs
	got []string
}

func (o *ownFs) SetOwner(n, a string) error { o.got = append(o.got, Clean(n)+"="+a); return nil }

func TestNewFilesGetTheUsersAccount(t *testing.T) {
	fsys := &ownFs{Fs: afero.NewMemMapFs()}
	afero.WriteFile(fsys, "/s/old.txt", []byte("x"), 0o644)
	u := NewUserFs([]*Mount{{Name: "S", Fs: &ensureDirFs{Fs: Sub(hideReserved(fsys), "/s")}, Perm: PermRead | PermWrite | PermDelete}})
	write := func(p string) {
		t.Helper()
		f, err := u.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	write("/S/nobody.txt") // no user, no account
	u.user = &store.User{Source: "local", Username: "jan"}
	write("/S/local.txt")
	if fsys.got != nil {
		t.Fatalf("owner set without an account: %v", fsys.got)
	}

	u.user = &store.User{Source: "entra", Username: "jan@example.com"}
	write("/S/m365.txt")
	u.user = &store.User{Source: "entra", Username: "jan@example.com", WindowsAccount: `CORP\jan`}
	write("/S/new.txt")
	write("/S/old.txt") // changed in place: keeps its owner
	if err := errors.Join(u.Mkdir("/S/dir", 0), u.MkdirAll("/S/dir/a/b", 0), u.Copy("/S/dir", "/S/copy")); err != nil {
		t.Fatal(err)
	}
	want := []string{"/s/m365.txt=jan@example.com"}
	for _, p := range []string{"new.txt", "dir", "dir/a", "dir/a/b", "copy", "copy/a", "copy/a/b"} {
		want = append(want, "/s/"+p+`=CORP\jan`)
	}
	if !reflect.DeepEqual(fsys.got, want) {
		t.Fatalf("got  %v\nwant %v", fsys.got, want)
	}
}
