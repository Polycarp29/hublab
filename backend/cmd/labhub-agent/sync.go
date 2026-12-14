package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"labhub/internal/proto"
)

// Sync works inside one folder through os.Root, so no file name or symlink
// can make it read or write anywhere else.

const uploadPrefix = ".labhub-upload-"

// sendTree streams the list of regular files under dir as JSON lines.
func (a *agent) sendTree(dir, transfer string) error {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	if _, err := os.ReadDir(dir); err != nil { // report this one properly, before streaming
		return err
	}
	pr, pw := io.Pipe()
	go func() {
		w := bufio.NewWriter(pw)
		enc := json.NewEncoder(w)
		var skipped int64
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil // deleted meanwhile
				}
				skipped++
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil // folders, symlinks, devices
			}
			if strings.HasPrefix(d.Name(), uploadPrefix) {
				// Our own partial copy. A day without a write means a power
				// cut left it behind.
				if fi, err := d.Info(); err == nil && len(d.Name()) == len(uploadPrefix)+16 && time.Since(fi.ModTime()) > 24*time.Hour {
					os.Remove(p)
				}
				return nil
			}
			rel, err := filepath.Rel(dir, p)
			rel = filepath.ToSlash(rel)
			if err != nil || !utf8.ValidString(rel) {
				skipped++
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			return enc.Encode(proto.TreeEntry{Path: rel, Size: fi.Size(), MTime: fi.ModTime().Unix(), Mode: fileMode(fi)})
		})
		if err == nil {
			err = enc.Encode(proto.TreeEntry{End: true, Skipped: skipped})
		}
		if err == nil {
			err = w.Flush()
		}
		pw.CloseWithError(err)
	}()
	resp, err := a.transferHTTP(http.MethodPost, transfer, pr, -1)
	pr.Close() // stops the walk if the hub went away
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// fileMode is what a file's permissions would be on Linux.
func fileMode(fi fs.FileInfo) uint32 {
	if !keepsModes {
		return 0o644
	}
	return uint32(fi.Mode().Perm())
}

func openInside(dir, rel string) (*os.File, int64, error) {
	rel, err := syncName(rel)
	if err != nil {
		return nil, 0, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, 0, err
	}
	defer root.Close()
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, 0, err
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = errNotFile
	}
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, fi.Size(), nil
}

func (a *agent) syncGet(dir, rel, transfer string) error {
	f, size, err := openInside(dir, rel)
	if err != nil {
		return err
	}
	defer f.Close()
	// The length isn't announced: a log that shrinks meanwhile is not a failure,
	// the next run copies it again.
	resp, err := a.transferHTTP(http.MethodPost, transfer, io.NopCloser(io.LimitReader(f, size)), -1)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func (a *agent) hashFile(dir, rel string) (string, error) {
	f, _, err := openInside(dir, rel)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, ctxReader{a.ctx, f}); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// syncPut saves one file, with the source's time and permissions, replacing an older copy.
func (a *agent) syncPut(req proto.FSReq) error {
	root, err := os.OpenRoot(req.Path)
	if err != nil {
		return err
	}
	defer root.Close()
	rel, err := syncName(req.To)
	if err != nil {
		return err
	}
	rel = filepath.Clean(rel)
	if fi, err := root.Lstat(rel); err == nil && !fi.Mode().IsRegular() {
		return errNotFile // never replace a folder or a symlink
	}
	if err := root.MkdirAll(filepath.Dir(rel), 0o777); err != nil {
		return err
	}
	rnd := make([]byte, 8)
	rand.Read(rnd)
	tmp := filepath.Join(filepath.Dir(rel), uploadPrefix+hex.EncodeToString(rnd))
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		f.Close()
		root.Remove(tmp) // already gone after a successful rename
	}()
	resp, err := a.transferHTTP(http.MethodGet, req.Transfer, nil, 0)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if _, err := io.Copy(f, resp.Body); err != nil {
		return err
	}
	if keepsModes {
		if err := f.Chmod(fs.FileMode(req.Mode) & 0o777); err != nil {
			return err
		}
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	t := time.Unix(req.MTime, 0)
	if err := root.Chtimes(tmp, t, t); err != nil {
		return err
	}
	return root.Rename(tmp, rel)
}
