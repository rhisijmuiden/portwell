package vfs

import "runtime"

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

// Traits implements Traiter.
func (r *rootedBackend) Traits() Traits { return TraitsOf(r.inner) }

// Traits implements Traiter.
func (l *localFs) Traits() Traits { return Traits{WindowsNames: windowsNames} }

// Traits implements Traiter.
func (s *smbFs) Traits() Traits { return Traits{WindowsNames: true, ReparseFiles: true} }

// Traits implements Traiter.
func (f *ftpFs) Traits() Traits { return Traits{CoarseTimes: true} }

const windowsNames = runtime.GOOS == "windows"
