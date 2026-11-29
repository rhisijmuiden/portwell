package vfs

import (
	"errors"
	"io/fs"
	"os"
	"testing"

	"github.com/spf13/afero"
)

func TestPermAndPaths(t *testing.T) {
	if p := ParsePerm("Read, delete,bogus"); p != PermRead|PermDelete || p.String() != "read,delete" {
		t.Fatalf("parse: %v", p)
	}
	for in, want := range map[string]string{"": "/", "a/../../b": "/b", `\Team\x`: "/Team/x", "/a//b/": "/a/b"} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUserFsPermissions(t *testing.T) {
	mem := afero.NewMemMapFs()
	afero.WriteFile(mem, "/drop/existing.txt", []byte("x"), 0o644)
	afero.WriteFile(mem, "/ro/a.txt", []byte("a"), 0o644)
	var events []Event
	u := NewUserFs([]*Mount{
		{Name: "Drop", Fs: Sub(mem, "/drop"), Perm: PermWrite},
		{Name: "RO", Fs: Sub(mem, "/ro"), Perm: PermRead},
		{Name: "None", Fs: Sub(mem, "/none"), Perm: 0},
	}).WithHooks(Hooks{OnEvent: func(e Event) { events = append(events, e) }})

	root, _ := u.ReadDir("/")
	if len(root) != 2 {
		t.Fatalf("root shows %d shares", len(root))
	}
	if _, err := u.ReadDir("/Drop"); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("listing an upload-only share: %v", err)
	}
	f, err := u.OpenFile("/Drop/new.txt", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.Write([]byte("hi"))
	f.Close()
	if _, err := u.OpenFile("/Drop/existing.txt", os.O_WRONLY|os.O_TRUNC, 0); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("overwrite without delete right: %v", err)
	}
	if err := u.Remove("/RO/a.txt"); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("delete in read-only share: %v", err)
	}
	if _, err := u.Stat("/None"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("share without rights is visible: %v", err)
	}
	if err := u.Rename("/RO/a.txt", "/Drop/a.txt"); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("move out of read-only share: %v", err)
	}
	if _, err := u.Stat("/ro/a.txt"); err != nil {
		t.Fatalf("case-insensitive share name: %v", err)
	}
	if len(events) == 0 || events[0].Action != "upload" || events[0].Bytes != 2 {
		t.Fatalf("events: %+v", events)
	}
}
