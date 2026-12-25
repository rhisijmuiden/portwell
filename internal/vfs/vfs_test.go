package vfs

import (
	"errors"
	"io/fs"
	"os"
	"testing"

	"github.com/spf13/afero"
)

func TestPermAndPaths(t *testing.T) {
	if p := ParsePerm("List, delete,bogus"); p != PermList|PermDelete || p.String() != "list,delete" {
		t.Fatalf("parse: %v", p)
	}
	// Names of the first version keep their old meaning.
	for in, want := range map[string]Perm{
		"read":              PermList | PermDownload,
		"write":             PermUpload | PermMkdir,
		"read,write":        PermReadOnly | PermUpload | PermMkdir,
		"read,write,delete": PermAll,
		"read,delete":       PermReadOnly | PermDelete | PermRename,
	} {
		if got := ParsePerm(in); got != want {
			t.Errorf("ParsePerm(%q) = %v, want %v", in, got, want)
		}
	}
	if s := PermAll.String(); s != "list,download,upload,append,overwrite,rename,delete,mkdir" || ParsePerm(s) != PermAll {
		t.Fatalf("round trip: %q", s)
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
		{Name: "Drop", Fs: Sub(mem, "/drop"), Perm: ParsePerm("write")},
		{Name: "RO", Fs: Sub(mem, "/ro"), Perm: PermReadOnly},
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
	if _, err := u.OpenFile("/Drop/existing.txt", os.O_WRONLY|os.O_APPEND, 0); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("append without delete right: %v", err)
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

func TestEachPermission(t *testing.T) {
	mem := afero.NewMemMapFs()
	setup := func() {
		afero.WriteFile(mem, "/s/a.txt", []byte("a"), 0o644)
		afero.WriteFile(mem, "/s/empty.txt", nil, 0o644)
		mem.MkdirAll("/s/dir", 0o755)
		mem.MkdirAll("/t", 0o755)
	}
	denied := func(err error) bool { return errors.Is(err, fs.ErrPermission) }
	view := func(p Perm) *UserFs {
		mem.RemoveAll("/s")
		mem.RemoveAll("/t")
		setup()
		return NewUserFs([]*Mount{{Name: "S", Fs: Sub(mem, "/s"), Perm: p}, {Name: "T", Fs: Sub(mem, "/t"), Perm: PermAll}})
	}
	open := func(u *UserFs, name string, flag int) error {
		f, err := u.OpenFile(name, flag, 0o644)
		if err == nil {
			f.Close()
		}
		return err
	}
	cases := []struct {
		name string
		need Perm
		op   func(u *UserFs) error
	}{
		{"list", PermList, func(u *UserFs) error { _, err := u.ReadDir("/S"); return err }},
		{"download", PermDownload, func(u *UserFs) error { return open(u, "/S/a.txt", os.O_RDONLY) }},
		{"upload", PermUpload, func(u *UserFs) error { return open(u, "/S/new.txt", os.O_WRONLY|os.O_CREATE|os.O_EXCL) }},
		{"upload into empty file", PermUpload, func(u *UserFs) error { return open(u, "/S/empty.txt", os.O_WRONLY|os.O_TRUNC) }},
		{"append", PermAppend, func(u *UserFs) error { return open(u, "/S/a.txt", os.O_WRONLY|os.O_APPEND) }},
		{"resume", PermAppend, func(u *UserFs) error { return open(u, "/S/a.txt", os.O_WRONLY) }},
		{"overwrite", PermOverwrite, func(u *UserFs) error { return open(u, "/S/a.txt", os.O_WRONLY|os.O_TRUNC) }},
		{"rename", PermRename, func(u *UserFs) error { return u.Rename("/S/a.txt", "/S/b.txt") }},
		{"rename over a file", PermRename | PermOverwrite, func(u *UserFs) error {
			afero.WriteFile(mem, "/s/b.txt", []byte("b"), 0o644)
			return u.Rename("/S/a.txt", "/S/b.txt")
		}},
		{"move to other share", PermRename | PermDownload | PermDelete, func(u *UserFs) error { return u.Rename("/S/a.txt", "/T/a.txt") }},
		{"delete", PermDelete, func(u *UserFs) error { return u.Remove("/S/a.txt") }},
		{"mkdir", PermMkdir, func(u *UserFs) error { return u.Mkdir("/S/new", 0o755) }},
		{"copy from", PermDownload, func(u *UserFs) error { return u.Copy("/S/a.txt", "/T/a.txt") }},
		{"copy to", PermUpload, func(u *UserFs) error { return u.Copy("/T/x.txt", "/S/x.txt") }},
	}
	for _, c := range cases {
		// With exactly the needed rights the operation works...
		if c.name == "copy to" {
			afero.WriteFile(mem, "/t/x.txt", []byte("x"), 0o644)
		}
		u := view(c.need)
		if c.name == "copy to" {
			afero.WriteFile(mem, "/t/x.txt", []byte("x"), 0o644)
		}
		if err := c.op(u); err != nil {
			t.Errorf("%s with %v: %v", c.name, c.need, err)
		}
		// ...and without one of them it is refused.
		for _, n := range permNames {
			if c.need&n.p == 0 {
				continue
			}
			u := view(PermAll &^ n.p)
			if c.name == "copy to" {
				afero.WriteFile(mem, "/t/x.txt", []byte("x"), 0o644)
			}
			if err := c.op(u); !denied(err) {
				t.Errorf("%s without %s: want permission error, got %v", c.name, n.name, err)
			}
		}
	}
}

func TestAppendCannotChangeExistingBytes(t *testing.T) {
	mem := afero.NewMemMapFs()
	afero.WriteFile(mem, "/s/a.txt", []byte("hello"), 0o644)
	u := NewUserFs([]*Mount{{Name: "S", Fs: Sub(mem, "/s"), Perm: PermList | PermDownload | PermUpload | PermAppend}})

	// A plain open (resume) starts at offset 0: writing there is refused.
	f, err := u.OpenFile("/S/a.txt", os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("XX")); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("write at 0: %v", err)
	}
	if _, err := f.WriteAt([]byte("XX"), 2); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("writeAt 2: %v", err)
	}
	if err := f.Truncate(1); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("truncate: %v", err)
	}
	// Resuming at the end works.
	if _, err := f.Seek(5, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(" world")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("!"), 11); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if b, _ := afero.ReadFile(mem, "/s/a.txt"); string(b) != "hello world!" {
		t.Fatalf("content: %q", b)
	}

	// With the overwrite right the same writes are allowed.
	u = NewUserFs([]*Mount{{Name: "S", Fs: Sub(mem, "/s"), Perm: PermAll}})
	f, _ = u.OpenFile("/S/a.txt", os.O_WRONLY, 0)
	if _, err := f.Write([]byte("J")); err != nil {
		t.Fatal(err)
	}
	f.Close()
}
