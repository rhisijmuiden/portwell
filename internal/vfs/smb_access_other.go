//go:build !windows

package vfs

import "errors"

// windows needs the SMB client of Windows.
func (s *smbFs) windows(func(*localFs) error) error { return errors.ErrUnsupported }

func (l *localFs) inherit(string) error { return errors.ErrUnsupported }
