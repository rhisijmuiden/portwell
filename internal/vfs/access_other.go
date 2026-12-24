//go:build !windows

package vfs

import "errors"

func (l *localFs) SetOwner(string, string) error           { return errors.ErrUnsupported }
func (l *localFs) CopyAccess(string, string) (bool, error) { return false, errors.ErrUnsupported }

// moved is only needed on NTFS, where a moved file keeps the permissions
// of the folder it came from.
func (l *localFs) moved(string, string) {}

// ResolveAccount checks a Windows account name.
func ResolveAccount(string) (string, error) { return "", errors.ErrUnsupported }
