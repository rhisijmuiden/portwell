package vfs

import (
	"context"
	"runtime"
)

// Traits describes how a storage backend differs from an ordinary file
// system. The zero value is a normal disk or share. Sync jobs use it to pick
// a safe way of writing and to know which differences mean nothing.
type Traits struct {
	// AtomicWrite: a file only becomes visible, complete, when Close
	// succeeds (object storage). Writing to a temporary name and renaming
	// is then pointless and, where a rename is a copy, expensive.
	AtomicWrite bool
	// NoEmptyDirs: a folder without files does not exist, so a missing
	// folder does not mean that somebody deleted it.
	NoEmptyDirs bool
	// CoarseTimes: listings can round modification times, and old files
	// can lose the time of day (plain FTP LIST).
	CoarseTimes bool
	// WindowsNames: names that Windows does not allow are refused.
	WindowsNames bool
	// ReparseFiles: files marked as links in a listing can be ordinary files
	// (deduplicated files on a Windows file server).
	ReparseFiles bool
	// NoModTimes: modification times cannot be set or do not come back as
	// they were set, so they only tell whether this side changed.
	NoModTimes bool
	// CaseInsensitive: names that differ only in case are the same file.
	CaseInsensitive bool
	// WriteBack: Close returns when the file is safe on this server and the
	// upload to the provider follows; Flush waits for it.
	WriteBack bool
}

// Traiter is implemented by backends that are not an ordinary file system.
type Traiter interface{ Traits() Traits }

// TraitsOf returns the traits of a backend.
func TraitsOf(b any) Traits {
	if t, ok := b.(Traiter); ok {
		return t.Traits()
	}
	return Traits{}
}

// Flusher is implemented by backends with the WriteBack trait.
type Flusher interface {
	// Flush waits until everything written so far reached the provider. It
	// returns an error when uploads keep failing.
	Flush(ctx context.Context) error
}

// Flush waits for pending uploads; other backends have none.
func Flush(ctx context.Context, b any) error {
	if f, ok := b.(Flusher); ok {
		return f.Flush(ctx)
	}
	return nil
}

// Refresher is implemented by backends that cache folder listings.
type Refresher interface {
	// Refresh forgets the cached listings of dir and everything below it.
	Refresh(dir string)
}

// Refresh makes the next listing of dir come from the storage itself.
func Refresh(b any, dir string) {
	if r, ok := b.(Refresher); ok {
		r.Refresh(dir)
	}
}

// Flush implements Flusher.
func (r *rootedBackend) Flush(ctx context.Context) error { return Flush(ctx, r.inner) }

// Refresh implements Refresher. The whole backend is refreshed, because the
// root folder inside it is not known here.
func (r *rootedBackend) Refresh(string) { Refresh(r.inner, "/") }

// Traits implements Traiter.
func (r *rootedBackend) Traits() Traits { return TraitsOf(r.inner) }

// Traits implements Traiter.
func (l *lazyFs) Traits() (t Traits) {
	_ = l.call(func(b Backend) error { t = TraitsOf(b); return nil })
	return t
}

// Flush implements Flusher.
func (l *lazyFs) Flush(ctx context.Context) error {
	return l.call(func(b Backend) error { return Flush(ctx, b) })
}

// Refresh implements Refresher.
func (l *lazyFs) Refresh(dir string) {
	_ = l.call(func(b Backend) error { Refresh(b, dir); return nil })
}

// Traits implements Traiter.
func (s *subFs) Traits() Traits { return TraitsOf(s.fs) }

// Flush implements Flusher.
func (s *subFs) Flush(ctx context.Context) error { return Flush(ctx, s.fs) }

// Refresh implements Refresher.
func (s *subFs) Refresh(dir string) { Refresh(s.fs, s.p(dir)) }

// Traits implements Traiter.
func (l *localFs) Traits() Traits {
	return Traits{WindowsNames: windowsNames, CaseInsensitive: windowsNames}
}

// Traits implements Traiter.
func (s *smbFs) Traits() Traits {
	return Traits{WindowsNames: true, CaseInsensitive: true, ReparseFiles: true}
}

// Traits implements Traiter.
func (f *ftpFs) Traits() Traits { return Traits{CoarseTimes: true} }

const windowsNames = runtime.GOOS == "windows"
