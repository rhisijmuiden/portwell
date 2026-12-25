package vfs

import (
	"testing"

	"github.com/hirochachacha/go-smb2"
)

func TestSMBPanicBecomesError(t *testing.T) {
	err := guardSMB(nil, func(*smb2.Share) error {
		var listing []byte
		_ = listing[4:] // what a broken folder listing does in the library
		return nil
	})
	if err == nil {
		t.Fatal("a panic in the SMB library was not reported as an error")
	}
}
