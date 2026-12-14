package phones

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"labhub/internal/lab"
)

// Files opens the storage of phones that share it in the labhub app. Nothing
// connects to a phone: the app asks, over and over, whether there is something
// to do, and then does it.
type Files struct {
	mu     sync.Mutex
	phones map[int64]*sharing
	jobs   map[string]*Job
}

type sharing struct {
	queue   chan *Job
	waiting int       // how many times it is asking now
	seen    time.Time // when it last asked
}

// Job is something for a phone to do.
type Job struct {
	ID        string `json:"id"`
	Op        string `json:"op"` // list, size, get, put, delete, media, thumb
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	Overwrite bool   `json:"overwrite"`
	Offset    int64  `json:"offset"` // get: where to start
	Length    int64  `json:"length"` // get: how much; 0 = the rest
	Px        int    `json:"px"`     // thumb: how big

	phone int64
	ctx   context.Context
	in    io.Reader // put: where it comes from
	out   io.Writer // get: where it goes
	moved chan error
	reply chan Reply
}

// Reply is how it went.
type Reply struct {
	Error string     `json:"error"`
	Code  int        `json:"code"`
	Size  int64      `json:"size"`
	Files []lab.File `json:"files"`
	Media []Media    `json:"media"`
}

// Media is a photo, video or piece of music.
type Media struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"` // image, video, audio
	Size   int64  `json:"size"`
	MTime  int64  `json:"mtime"`
	Secs   int    `json:"secs,omitempty"`
	Album  string `json:"album,omitempty"` // the folder it is in
	Title  string `json:"title,omitempty"`
	Artist string `json:"artist,omitempty"`
}

var ErrNotShared = errors.New("the phone isn't sharing its files: open the labhub app on it and turn that on")

func NewFiles() *Files { return &Files{phones: map[int64]*sharing{}, jobs: map[string]*Job{}} }

func (f *Files) of(phone int64) *sharing {
	s := f.phones[phone]
	if s == nil {
		s = &sharing{queue: make(chan *Job, 64)}
		f.phones[phone] = s
	}
	return s
}

// Sharing: the phone's files can be opened now.
func (f *Files) Sharing(phone int64) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.phones[phone]
	return s != nil && (s.waiting > 0 || time.Since(s.seen) < 8*time.Second)
}

// Stopped: the phone says it shares no more.
func (f *Files) Stopped(phone int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.phones, phone)
}

// Wait is a phone asking for something to do; nil = nothing for now.
func (f *Files) Wait(ctx context.Context, phone int64, limit time.Duration) *Job {
	f.mu.Lock()
	s := f.of(phone)
	s.waiting++
	s.seen = time.Now()
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		s.waiting--
		s.seen = time.Now()
		f.mu.Unlock()
	}()
	t := time.NewTimer(limit)
	defer t.Stop()
	for {
		select {
		case j := <-s.queue:
			if j.ctx.Err() == nil { // somebody still wants it
				return j
			}
		case <-ctx.Done():
			return nil
		case <-t.C:
			return nil
		}
	}
}

// job finds what a phone is doing. It can only touch its own.
func (f *Files) job(phone int64, id string) *Job {
	f.mu.Lock()
	defer f.mu.Unlock()
	if j := f.jobs[id]; j != nil && j.phone == phone {
		return j
	}
	return nil
}

// Done is a phone saying how it went.
func (f *Files) Done(phone int64, id string, r Reply) bool {
	j := f.job(phone, id)
	if j == nil {
		return false
	}
	select {
	case j.reply <- r:
	default:
	}
	return true
}

// Take receives a file that a phone sends. whole = its size.
func (f *Files) Take(phone int64, id string, body io.Reader, whole int64) error {
	j := f.job(phone, id)
	if j == nil || j.out == nil {
		return errors.New("nobody is waiting for that")
	}
	n, err := io.Copy(j.out, body)
	if err == nil && n != whole {
		err = errors.New("the file didn't arrive whole")
	}
	select {
	case j.moved <- err:
	default:
	}
	return err
}

// Give sends a phone the file it is to save.
func (f *Files) Give(phone int64, id string, w http.ResponseWriter) error {
	j := f.job(phone, id)
	if j == nil || j.in == nil {
		return errors.New("nothing is waiting for that")
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	if j.Size >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(j.Size, 10))
	}
	n, err := io.Copy(w, j.in)
	if err == nil && j.Size >= 0 && n != j.Size {
		err = errors.New("the file isn't whole")
	}
	return err
}

func (f *Files) run(ctx context.Context, phone int64, limit time.Duration, j *Job) (Reply, error) {
	p := path.Clean(j.Path)
	if (p != "/sdcard" && !strings.HasPrefix(p, "/sdcard/")) || strings.ContainsAny(p, "\x00\r\n") || len(p) > 1000 {
		return Reply{}, lab.ErrPath
	}
	if !f.Sharing(phone) {
		return Reply{}, ErrNotShared
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	id := make([]byte, 16)
	rand.Read(id)
	j.ID, j.Path, j.phone, j.ctx = hex.EncodeToString(id), p, phone, ctx
	j.reply, j.moved = make(chan Reply, 1), make(chan error, 1)
	f.mu.Lock()
	f.jobs[j.ID] = j
	q := f.of(phone).queue
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		delete(f.jobs, j.ID)
		f.mu.Unlock()
	}()
	select {
	case q <- j:
	default:
		return Reply{}, errors.New("the phone is busy: try again in a moment")
	}
	late := func() error {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return errors.New("the phone didn't answer in time")
		}
		return ctx.Err()
	}
	var r Reply
	select {
	case r = <-j.reply:
	case err := <-j.moved: // the file came first: its word comes next
		if err != nil {
			return r, err
		}
		select {
		case r = <-j.reply:
		case <-time.After(10 * time.Second):
		case <-ctx.Done():
			return r, late()
		}
	case <-ctx.Done():
		return r, late()
	}
	switch {
	case r.Error == "":
		return r, nil
	case r.Code == http.StatusConflict:
		return r, lab.ErrExists
	case r.Code == http.StatusBadRequest:
		return r, lab.ErrPath
	}
	if rs := []rune(r.Error); len(rs) > 200 {
		r.Error = string(rs[:200])
	}
	return r, errors.New(r.Error)
}

func (f *Files) List(ctx context.Context, phone int64, dir string) ([]lab.File, error) {
	r, err := f.run(ctx, phone, 30*time.Second, &Job{Op: "list", Path: dir})
	out := []lab.File{}
	for _, x := range r.Files {
		if x.Name != "" && !strings.ContainsAny(x.Name, "/\x00") && len(out) < 5000 {
			out = append(out, x)
		}
	}
	return out, err
}

func (f *Files) Size(ctx context.Context, phone int64, file string) (int64, error) {
	r, err := f.run(ctx, phone, 30*time.Second, &Job{Op: "size", Path: file})
	return max(r.Size, 0), err
}

// Part is length bytes of a file, from offset on.
func (f *Files) Part(ctx context.Context, phone int64, file string, offset, length int64, w io.Writer) error {
	_, err := f.run(ctx, phone, time.Hour, &Job{Op: "get", Path: file, Offset: offset, Length: length, out: w})
	return err
}

// Thumb is a small picture (JPEG) of a photo, video or song.
func (f *Files) Thumb(ctx context.Context, phone int64, file string, px int, w io.Writer) error {
	_, err := f.run(ctx, phone, time.Minute, &Job{Op: "thumb", Path: file, Px: min(max(px, 64), 2048), out: w})
	return err
}

// Media is what the phone's own gallery knows, newest first.
func (f *Files) Media(ctx context.Context, phone int64) ([]Media, error) {
	r, err := f.run(ctx, phone, time.Minute, &Job{Op: "media", Path: "/sdcard"})
	out := []Media{}
	for _, m := range r.Media {
		if strings.HasPrefix(m.Path, "/sdcard/") && (m.Kind == "image" || m.Kind == "video" || m.Kind == "audio") {
			out = append(out, m)
		}
	}
	return out, err
}

func (f *Files) Get(ctx context.Context, phone int64, file string, w io.Writer) error {
	_, err := f.run(ctx, phone, time.Hour, &Job{Op: "get", Path: file, out: w})
	return err
}

func (f *Files) Put(ctx context.Context, phone int64, file string, r io.Reader, size int64, overwrite bool) error {
	_, err := f.run(ctx, phone, time.Hour, &Job{Op: "put", Path: file, in: r, Size: size, Overwrite: overwrite})
	return err
}

func (f *Files) Delete(ctx context.Context, phone int64, file string) error {
	_, err := f.run(ctx, phone, 30*time.Second, &Job{Op: "delete", Path: file})
	return err
}
