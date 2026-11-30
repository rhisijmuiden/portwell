package server

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"time"

	pmail "github.com/rhisijmuiden/portwell/internal/mail"
	"github.com/rhisijmuiden/portwell/internal/store"
)

// uploadQuiet is how long an upload request must be quiet before its
// owner gets one mail with everything that arrived.
var uploadQuiet = 2 * time.Minute

// uploadNotifier collects files that arrive through upload request links
// and mails the link owner once per batch.
type uploadNotifier struct {
	s       *Server
	mu      sync.Mutex
	batches map[string]*uploadBatch
}

type uploadBatch struct {
	link  *store.Link
	owner *store.User
	from  string
	email string
	files []string
	bytes int64
	timer *time.Timer
}

func newUploadNotifier(s *Server) *uploadNotifier {
	return &uploadNotifier{s: s, batches: map[string]*uploadBatch{}}
}

func (n *uploadNotifier) add(l *store.Link, owner *store.User, name string, size int64, from, email string) {
	if owner == nil || !strings.Contains(owner.Email, "@") {
		return
	}
	key := l.ID + "\x00" + strings.ToLower(from)
	n.mu.Lock()
	defer n.mu.Unlock()
	b := n.batches[key]
	if b == nil {
		b = &uploadBatch{link: l, owner: owner, from: from, email: email}
		n.batches[key] = b
		b.timer = time.AfterFunc(uploadQuiet, func() { n.send(key) })
	} else {
		b.timer.Reset(uploadQuiet)
	}
	b.files = append(b.files, name)
	b.bytes += size
	if email != "" {
		b.email = email
	}
}

func (n *uploadNotifier) send(key string) {
	n.mu.Lock()
	b := n.batches[key]
	delete(n.batches, key)
	n.mu.Unlock()
	if b == nil || n.s.mail == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if !n.s.mail.Enabled(ctx) {
		return
	}
	name := b.owner.DisplayName
	if name == "" {
		name = b.owner.Username
	}
	link := ""
	if base := n.s.BaseURL(); base != "" {
		link = base + "/files?path=" + url.QueryEscape(b.link.Path)
	}
	err := n.s.mail.Send(ctx, pmail.Message{To: []string{b.owner.Email}, Template: pmail.TplUploads, Data: pmail.UploadsData{
		Name: name, Title: b.link.Title, Folder: b.link.Path, From: b.from, Email: b.email, Files: b.files, Bytes: b.bytes, URL: link,
	}})
	if err != nil {
		n.s.log.Warn("upload request notification not sent", "link", b.link.ID, "err", err)
	}
}
