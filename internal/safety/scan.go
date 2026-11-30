package safety

import (
	"context"
	"errors"
	"path"
	"time"

	pmail "github.com/rhisijmuiden/portwell/internal/mail"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// Written implements vfs.Guard: it scans the new file for viruses and
// counts it against the quota.
func (s *Service) Written(t vfs.Target, n int64) error {
	if err := s.scan(t, n); err != nil {
		return err
	}
	s.quota.changed(t, n-t.Replaced, false)
	return nil
}

func (s *Service) scan(t vfs.Target, n int64) error {
	av := s.Settings().Antivirus
	if !av.Enabled || n == 0 || n > int64(av.MaxSizeMB)<<20 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	b, err := s.backend(ctx, t.Mount.BackendID)
	if err != nil {
		return nil
	}
	src := t.BackendPath()
	f, err := b.Open(src)
	if err != nil {
		return nil
	}
	res, err := Clamd{Address: av.Address}.Scan(ctx, f)
	f.Close()
	uid, uname := username(t.User)
	if errors.Is(err, errTooLarge) {
		return nil
	}
	if err != nil {
		s.o.Log.Warn("virus scan failed", "path", t.ViewPath(), "err", err)
		if av.OnError != OnErrorBlock {
			return nil
		}
		_ = b.Remove(src)
		s.o.Audit.Add(store.AuditEvent{UserID: uid, Username: uname, Protocol: "scan", Action: "scan_failed", Path: t.ViewPath(), Bytes: n, OK: false, Detail: err.Error()})
		s.quota.dirty(s.quota.key(t))
		return vfs.ErrScanFailed
	}
	if !res.Infected {
		return nil
	}

	// Infected: keep it out of reach.
	action := av.Action
	if action == ActionQuarantine {
		item := &store.BinItem{ID: store.NewID(), Kind: store.BinQuarantine, BackendID: t.Mount.BackendID, Path: src, Size: n, UserID: uid, Username: uname, Detail: res.Signature}
		item.Stored = path.Join(quarantineDir, item.ID)
		if err := b.MkdirAll(quarantineDir, 0o700); err == nil && b.Rename(src, item.Stored) == nil {
			if err := s.o.Store.AddBinItem(ctx, item); err != nil {
				_ = b.Remove(item.Stored)
				action = ActionDelete
			}
		} else {
			action = ActionDelete
		}
	}
	if action == ActionDelete {
		_ = b.Remove(src)
	}
	s.o.Log.Warn("virus found in upload", "path", t.ViewPath(), "user", uname, "signature", res.Signature, "action", action)
	s.o.Audit.Add(store.AuditEvent{UserID: uid, Username: uname, Protocol: "scan", Action: "virus_found", Path: t.ViewPath(), Bytes: n, OK: false, Detail: res.Signature + " (" + action + ")"})
	if av.NotifyAdmins {
		s.sendMail(s.adminEmails(ctx), pmail.TplVirusFound, pmail.VirusData{
			FileName: path.Base(src), Path: t.ViewPath(), Signature: res.Signature, Username: uname,
			Quarantined: action == ActionQuarantine, At: time.Now(), URL: s.o.BaseURL() + "/protection",
		})
	}
	return &vfs.InfectedError{Signature: res.Signature}
}

// ReleaseQuarantine puts a quarantined file back (an administrator decided
// it is a false positive).
func (s *Service) ReleaseQuarantine(ctx context.Context, it *store.BinItem) (string, error) {
	return s.Restore(ctx, it)
}
