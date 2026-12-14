package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"labhub/internal/proto"
)

const (
	maxEntries  = 5000
	maxListJSON = 600 << 10 // base64 adds a third; the hub accepts 1 MiB per message
)

var errRange = errors.New("the file is shorter than that")

var (
	errProtected    = errors.New("labhub won't touch this: the server or labhub itself depends on it")
	errNotMine      = errors.New("this belongs to another user, and labhub isn't allowed to control it on this server")
	errChanged      = errors.New("that program has already ended")
	errPrivate      = errors.New("this is where labhub keeps deployed apps; it isn't open to browsing")
	errNotInstalled = errors.New("remote desktop isn't installed on this server")
	errNoContainers = errors.New("Docker isn't installed on this server")
)

func readFile(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

var errNotFile = errors.New("not a regular file")

// handleFS runs one file operation with the agent user's own permissions.
func (a *agent) handleFS(id string, req proto.FSReq) {
	if !strings.HasPrefix(req.Op, "desktop-") { // those may last for hours
		a.fsSlots <- struct{}{}
		defer func() { <-a.fsSlots }()
	}

	out, err := a.doFS(req)
	m := proto.Msg{Type: proto.TypeFSDone, Session: id}
	if err != nil {
		m.Error, m.Code = fsError(err)
	} else if out != nil {
		m.Data, _ = json.Marshal(out)
	}
	a.send(m)
}

func (a *agent) doFS(req proto.FSReq) (any, error) {
	if err := mayBrowse(req); err != nil {
		return nil, err
	}
	if req.Op == proto.FSTerms {
		return terms.list(), nil
	}
	if out, err, done := a.platformFS(req); done {
		return out, err
	}
	if req.Op == proto.FSList && req.Path == "" {
		req.Path = homePath()
	}
	if out := listRoot(req); out != nil {
		return out, nil
	}
	path, err := localPath(req.Path)
	if err != nil {
		return nil, err
	}
	req.Path = path
	switch req.Op {
	case proto.FSList:
		out, err := listDir(path)
		if out != nil {
			out.Path = wirePath(path)
		}
		return out, err
	case proto.FSMkdir:
		return nil, os.Mkdir(path, 0o777) // the umask applies
	case proto.FSRename:
		to, err := localPath(req.To)
		if err != nil {
			return nil, err
		}
		if _, err := os.Lstat(to); err == nil {
			return nil, fs.ErrExist
		}
		return nil, os.Rename(path, to)
	case proto.FSDelete:
		return nil, os.Remove(path) // refuses folders that aren't empty
	case proto.FSGet:
		return nil, a.sendFile(path, req)
	case proto.FSPut:
		return nil, a.receiveFile(path, req.Overwrite, req.Transfer)
	case proto.FSTree:
		return nil, a.sendTree(path, req.Transfer)
	case proto.FSHash:
		return a.hashFile(path, req.To)
	case proto.FSSyncGet:
		return nil, a.syncGet(path, req.To, req.Transfer)
	case proto.FSSyncPut:
		return nil, a.syncPut(req)
	}
	return nil, fmt.Errorf("this agent doesn't support %q", req.Op)
}

func listDir(path string) (*proto.FSListing, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	names, err := f.ReadDir(maxEntries + 1)
	if err != nil && err != io.EOF {
		return nil, err
	}
	out := &proto.FSListing{Path: path, Entries: []proto.FSEntry{}}
	size := 0
	for i, d := range names {
		fi, err := d.Info()
		if err != nil {
			continue // deleted meanwhile
		}
		e := proto.FSEntry{Name: d.Name(), Link: fi.Mode()&fs.ModeSymlink != 0, Mode: fi.Mode().String(), Hidden: hiddenFile(fi)}
		if e.Link {
			if target, err := os.Stat(filepath.Join(path, d.Name())); err == nil {
				fi = target
			}
		}
		switch {
		case fi.IsDir():
			e.Type = "dir"
		case fi.Mode().IsRegular():
			e.Type, e.Size = "file", fi.Size()
		default:
			e.Type = "other"
		}
		e.MTime = fi.ModTime().Unix()
		b, _ := json.Marshal(e)
		size += len(b) + 1
		if i >= maxEntries || size > maxListJSON {
			out.Truncated = true
			break
		}
		out.Entries = append(out.Entries, e)
	}
	return out, nil
}

// sendFile streams a file to the hub (a download).
func (a *agent) sendFile(path string, req proto.FSReq) error {
	// O_NONBLOCK: opening a pipe must not hang; it has no effect on files.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return errNotFile
	}
	var body io.Reader = f
	size := fi.Size()
	total := size
	if req.Offset > 0 || req.Length > 0 {
		if req.Offset < 0 || req.Length < 0 || req.Offset >= size {
			return errRange
		}
		if _, err := f.Seek(req.Offset, io.SeekStart); err != nil {
			return err
		}
		size -= req.Offset
		if req.Length > 0 {
			size = min(size, req.Length)
		}
	}
	if size > 0 {
		body = io.LimitReader(f, size) // a growing log must match the length we announce
	} else {
		size = -1 // empty, or a /proc file that reports no size
	}
	resp, err := a.transferHTTP(http.MethodPost, req.Transfer, io.NopCloser(body), size, proto.HeaderTotal, strconv.FormatInt(total, 10))
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

// receiveFile saves an upload. It writes a temporary file beside the target
// and moves it into place only once every byte has arrived.
func (a *agent) receiveFile(path string, overwrite bool, transfer string) (err error) {
	mode := fs.FileMode(0)
	if fi, err := os.Stat(path); err == nil {
		if !overwrite {
			return fs.ErrExist
		}
		if !fi.Mode().IsRegular() {
			return errNotFile
		}
		mode = fi.Mode().Perm()
		if path, err = filepath.EvalSymlinks(path); err != nil { // replace the file, keep the link
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	rnd := make([]byte, 8)
	rand.Read(rnd)
	tmp := filepath.Join(filepath.Dir(path), uploadPrefix+hex.EncodeToString(rnd))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666) // the umask applies
	if err != nil {
		return err
	}
	defer func() {
		f.Close()
		os.Remove(tmp) // already gone after a successful rename
	}()
	if mode != 0 && keepsModes {
		if err := f.Chmod(mode); err != nil {
			return err
		}
	}

	resp, err := a.transferHTTP(http.MethodGet, transfer, nil, 0)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if _, err := io.Copy(f, resp.Body); err != nil { // an interrupted upload fails here
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if overwrite {
		return os.Rename(tmp, path)
	}
	// Link refuses to replace a file that appeared meanwhile. Some
	// filesystems (FAT) have no links; there, check and rename.
	err = os.Link(tmp, path)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		return fs.ErrExist
	}
	return os.Rename(tmp, path)
}

func (a *agent) transferHTTP(method, transfer string, body io.ReadCloser, size int64, header ...string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(a.ctx, method, a.transferURL+transfer, body)
	if err != nil {
		return nil, err
	}
	req.Header = a.header.Clone()
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	if body != nil {
		req.ContentLength = size
	}
	resp, err := hubClient().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("the hub ended the transfer (HTTP %d)", resp.StatusCode)
	}
	return resp, nil
}

// fsError turns an error into a message for people and an HTTP-style status.
func fsError(err error) (string, int) {
	if msg, code, ok := platformError(err); ok {
		return msg, code
	}
	switch {
	case errors.Is(err, errNotInstalled):
		return err.Error(), proto.CodeNotInstalled
	case errors.Is(err, errPrivate), errors.Is(err, errProtected), errors.Is(err, errNotMine):
		return err.Error(), http.StatusForbidden
	case errors.Is(err, errNoContainers):
		return err.Error(), http.StatusNotFound
	case errors.Is(err, errChanged):
		return err.Error(), http.StatusGone
	case errors.Is(err, errRange):
		return err.Error(), http.StatusRequestedRangeNotSatisfiable
	case errors.Is(err, fs.ErrNotExist):
		return "no such file or folder", http.StatusNotFound
	case errors.Is(err, fs.ErrPermission):
		return "permission denied: the agent's user can't do this", http.StatusForbidden
	case errors.Is(err, syscall.ENOTEMPTY):
		return "the folder isn't empty", http.StatusConflict
	case errors.Is(err, fs.ErrExist):
		return "something with that name already exists", http.StatusConflict
	case errors.Is(err, syscall.ENOTDIR):
		return "not a folder", http.StatusBadRequest
	case errors.Is(err, syscall.ENOSPC):
		return proto.MsgDiskFull, http.StatusBadRequest
	case errors.Is(err, syscall.EXDEV):
		return "can't move between different disks", http.StatusBadRequest
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return err.Error(), http.StatusBadRequest
}
