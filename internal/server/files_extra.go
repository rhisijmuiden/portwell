package server

import (
	"archive/zip"
	"context"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/afero"

	"github.com/rhisijmuiden/portwell/internal/vfs"
)

// handleFilesZip streams the selected files and folders as one zip file
// (?path=a&path=b).
func (s *Server) handleFilesZip(w http.ResponseWriter, r *http.Request) {
	view, _, ok := s.webView(w, r)
	if !ok {
		return
	}
	paths := r.URL.Query()["path"]
	if len(paths) == 0 {
		badRequest(w, "Choose at least one file or folder.")
		return
	}
	for i, p := range paths {
		paths[i] = vfs.Clean(p)
		if _, err := view.Stat(paths[i]); err != nil {
			fileError(w, err)
			return
		}
	}
	writeZip(r.Context(), w, view, paths, zipName(paths))
}

func zipName(paths []string) string {
	name := "portwell"
	if len(paths) == 1 && paths[0] != "/" {
		name = path.Base(paths[0])
	} else if len(paths) > 1 {
		if d := path.Base(path.Dir(paths[0])); d != "/" && d != "." {
			name = d
		}
	}
	return name + ".zip"
}

// writeZip writes paths (files or whole folders) into a zip stream.
func writeZip(ctx context.Context, w http.ResponseWriter, fsys afero.Fs, paths []string, name string) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	zw := zip.NewWriter(w)
	defer zw.Close()
	var add func(p, rel string) error
	add = func(p, rel string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		fi, err := fsys.Stat(p)
		if err != nil {
			return nil // skip what vanished or is not readable
		}
		if fi.IsDir() {
			if _, err := zw.CreateHeader(&zip.FileHeader{Name: rel + "/", Modified: fi.ModTime(), Method: zip.Store}); err != nil {
				return err
			}
			list, err := vfs.ReadDir(fsys, p)
			if err != nil {
				return nil
			}
			for _, c := range list {
				if err := add(path.Join(p, c.Name()), rel+"/"+c.Name()); err != nil {
					return err
				}
			}
			return nil
		}
		f, err := fsys.Open(p)
		if err != nil {
			return nil
		}
		defer f.Close()
		hdr := &zip.FileHeader{Name: rel, Modified: fi.ModTime(), Method: zip.Deflate}
		if compressed(p) {
			hdr.Method = zip.Store
		}
		hdr.SetMode(0o644)
		dst, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		_, err = io.Copy(dst, f)
		return err
	}
	for _, p := range paths {
		base := path.Base(p)
		if p == "/" {
			base = "portwell"
		}
		if err := add(p, base); err != nil {
			return
		}
	}
}

// compressed reports file types that do not shrink further.
func compressed(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".zip", ".gz", ".tgz", ".7z", ".rar", ".xz", ".bz2", ".zst", ".jpg", ".jpeg", ".png", ".gif", ".webp", ".heic",
		".mp4", ".mkv", ".mov", ".avi", ".webm", ".mp3", ".m4a", ".aac", ".ogg", ".flac", ".docx", ".xlsx", ".pptx", ".pdf":
		return true
	}
	return false
}

// handleFilesSearch finds files and folders by name below ?path= (&q=).
func (s *Server) handleFilesSearch(w http.ResponseWriter, r *http.Request) {
	view, _, ok := s.webView(w, r)
	if !ok {
		return
	}
	root := vfs.Clean(r.URL.Query().Get("path"))
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if len([]rune(q)) < 2 {
		badRequest(w, "Type at least two characters.")
		return
	}
	const maxResults, maxDirs = 200, 4000
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	out := []fileEntry{}
	queue := []string{root}
	dirs, truncated := 0, false
	for len(queue) > 0 && len(out) < maxResults {
		if ctx.Err() != nil || dirs >= maxDirs {
			truncated = true
			break
		}
		dir := queue[0]
		queue = queue[1:]
		dirs++
		list, err := vfs.ReadDir(view, dir)
		if err != nil {
			continue
		}
		for _, fi := range list {
			p := path.Join(dir, fi.Name())
			if fi.IsDir() {
				queue = append(queue, p)
			}
			if strings.Contains(strings.ToLower(fi.Name()), q) {
				out = append(out, toEntry(p, fi))
				if len(out) >= maxResults {
					truncated = true
					break
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": root, "query": q, "entries": out, "truncated": truncated})
}

func toEntry(p string, fi fs.FileInfo) fileEntry {
	e := fileEntry{Name: fi.Name(), Path: p, IsDir: fi.IsDir(), ModTime: fi.ModTime().UTC()}
	if !e.IsDir {
		e.Size, e.Type = fi.Size(), mime.TypeByExtension(path.Ext(fi.Name()))
	}
	return e
}

// handleFilesStat returns one entry (used after uploads and by previews).
func (s *Server) handleFilesStat(w http.ResponseWriter, r *http.Request) {
	view, _, ok := s.webView(w, r)
	if !ok {
		return
	}
	p := vfs.Clean(r.URL.Query().Get("path"))
	fi, err := view.Stat(p)
	if err != nil {
		fileError(w, err)
		return
	}
	e := toEntry(p, fi)
	if p == "/" {
		e.Name = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": e, "permissions": view.PermAt(p).Strings()})
}

// uniqueName returns p, or "name (2).ext" style variants when p exists.
func uniqueName(fsys afero.Fs, p string) string {
	if _, err := fsys.Stat(p); err != nil {
		return p
	}
	dir, base := path.Split(p)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 2; i < 1000; i++ {
		c := path.Join(dir, stem+" ("+strconv.Itoa(i)+")"+ext)
		if _, err := fsys.Stat(c); err != nil {
			return c
		}
	}
	return path.Join(dir, stem+" ("+time.Now().Format("20060102-150405")+")"+ext)
}
