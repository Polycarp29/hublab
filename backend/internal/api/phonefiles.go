package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"labhub/internal/auth"
	"labhub/internal/lab"
	"labhub/internal/phones"
	"labhub/internal/store"
)

// storageOf is a device's files, however it is connected: "phone-7" is a phone
// that shares them in the labhub app, anything else is one on adb.
type storageOf interface {
	Files(ctx context.Context, dir string) ([]lab.File, error)
	Size(ctx context.Context, file string) (int64, error)
	Get(ctx context.Context, file string, w io.Writer) error
	Part(ctx context.Context, file string, offset, length int64, w io.Writer) error
	Put(ctx context.Context, file string, r io.Reader, size int64, overwrite bool) error
	Delete(ctx context.Context, file string) error
}

func (api *API) storageOf(serial string) storageOf {
	if n, ok := strings.CutPrefix(serial, "phone-"); ok {
		if id, err := strconv.ParseInt(n, 10, 64); err == nil {
			return appFiles{api.phoneFiles, id}
		}
	}
	return adbFiles{api.lab, serial}
}

type adbFiles struct {
	l      *lab.Lab
	serial string
}

func (a adbFiles) Files(ctx context.Context, dir string) ([]lab.File, error) {
	return a.l.Files(ctx, a.serial, dir)
}
func (a adbFiles) Size(ctx context.Context, f string) (int64, error) {
	return a.l.Size(ctx, a.serial, f)
}
func (a adbFiles) Get(ctx context.Context, f string, w io.Writer) error {
	return a.l.Get(ctx, a.serial, f, w)
}
func (a adbFiles) Put(ctx context.Context, f string, r io.Reader, size int64, over bool) error {
	return a.l.Put(ctx, a.serial, f, r, size, over)
}
func (a adbFiles) Part(ctx context.Context, f string, offset, length int64, w io.Writer) error {
	return a.l.Part(ctx, a.serial, f, offset, length, w)
}
func (a adbFiles) Delete(ctx context.Context, f string) error { return a.l.Delete(ctx, a.serial, f) }

type appFiles struct {
	f  *phones.Files
	id int64
}

func (a appFiles) Files(ctx context.Context, dir string) ([]lab.File, error) {
	return a.f.List(ctx, a.id, dir)
}
func (a appFiles) Size(ctx context.Context, f string) (int64, error) { return a.f.Size(ctx, a.id, f) }
func (a appFiles) Get(ctx context.Context, f string, w io.Writer) error {
	return a.f.Get(ctx, a.id, f, w)
}
func (a appFiles) Put(ctx context.Context, f string, r io.Reader, size int64, over bool) error {
	return a.f.Put(ctx, a.id, f, r, size, over)
}
func (a appFiles) Part(ctx context.Context, f string, offset, length int64, w io.Writer) error {
	return a.f.Part(ctx, a.id, f, offset, length, w)
}
func (a appFiles) Delete(ctx context.Context, f string) error { return a.f.Delete(ctx, a.id, f) }

// labView shows a file in place rather than as a download, and in parts, so
// that a video can be skipped through.
func (api *API) labView(w http.ResponseWriter, r *http.Request, serial, p string) {
	if api.keptPhoto(w, r, serial, p) {
		return
	}
	dev := api.storageOf(serial)
	size, err := dev.Size(r.Context(), p)
	if err != nil {
		labErr(w, err)
		return
	}
	offset, length, ranged := parseRange(r.Header.Get("Range"))
	if ranged && offset >= size {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
		writeErr(w, http.StatusRequestedRangeNotSatisfiable, "the file is shorter than that")
		return
	}
	if offset == 0 {
		api.audit(r, auth.UserFrom(r.Context()).Username, serial, "lab", "Viewed "+p)
	}
	viewHeaders(w.Header(), p)
	w.Header().Set("Accept-Ranges", "bytes")
	if !ranged {
		w.Header().Set("Content-Length", fmt.Sprint(size))
		err = dev.Get(r.Context(), p, w)
	} else {
		if length == 0 || length > size-offset {
			length = size - offset
		}
		w.Header().Set("Content-Length", fmt.Sprint(length))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, offset+length-1, size))
		w.WriteHeader(http.StatusPartialContent)
		err = dev.Part(r.Context(), p, offset, length, w)
	}
	if err != nil { // often just the viewer being closed
		panic(http.ErrAbortHandler)
	}
}

func (api *API) labMedia(w http.ResponseWriter, r *http.Request) {
	a, ok := api.storageOf(r.PathValue("serial")).(appFiles)
	if !ok {
		writeErr(w, http.StatusConflict, "this needs the labhub app on the phone")
		return
	}
	if r.URL.Query().Get("kept") == "1" { // at once, without asking the phone
		if api.phoneCache != nil {
			if g, ok := api.phoneCache.Gallery(a.id); ok {
				writeJSON(w, http.StatusOK, g)
				return
			}
		}
		writeErr(w, http.StatusNotFound, "nothing was kept")
		return
	}
	list, err := a.f.Media(r.Context(), a.id)
	if err == nil {
		g := phones.Gallery{Items: list, At: time.Now().Unix(), Live: true}
		if api.phoneCache != nil {
			api.phoneCache.PutGallery(a.id, g)
		}
		writeJSON(w, http.StatusOK, g)
		return
	}
	if api.phoneCache != nil && !errors.Is(err, context.Canceled) {
		if g, ok := api.phoneCache.Gallery(a.id); ok { // as it was when the phone last answered
			writeJSON(w, http.StatusOK, g)
			return
		}
	}
	labErr(w, err)
}

func (api *API) labThumb(w http.ResponseWriter, r *http.Request) {
	a, ok := api.storageOf(r.PathValue("serial")).(appFiles)
	if !ok {
		writeErr(w, http.StatusConflict, "this needs the labhub app on the phone")
		return
	}
	q := r.URL.Query()
	px, _ := strconv.Atoi(q.Get("px"))
	key := fmt.Sprint("thumb ", px, " ", q.Get("v"), " ", q.Get("path"))
	var pic []byte
	if api.phoneCache != nil {
		pic = api.phoneCache.Get(a.id, key)
	}
	if pic == nil {
		var b bytes.Buffer
		if err := a.f.Thumb(r.Context(), a.id, q.Get("path"), px, &b); err != nil {
			labErr(w, err)
			return
		}
		if !bytes.HasPrefix(b.Bytes(), []byte{0xFF, 0xD8, 0xFF}) { // whatever the phone says, only ever a picture
			writeErr(w, http.StatusBadGateway, "the phone sent no picture")
			return
		}
		pic = b.Bytes()
		if api.phoneCache != nil {
			api.phoneCache.Put(a.id, key, pic)
		}
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Write(pic)
}

// maxKept is how big a photo may be to be kept for later.
const maxKept = 15 << 20

// keptPhoto shows a photo that was looked at before, or fetches it and keeps it. False = it isn't one to keep.
func (api *API) keptPhoto(w http.ResponseWriter, r *http.Request, serial, p string) bool {
	a, ok := api.storageOf(serial).(appFiles)
	v := r.URL.Query().Get("v") // when the photo was last changed
	if !ok || api.phoneCache == nil || v == "" || !strings.HasPrefix(viewTypes[strings.ToLower(path.Ext(p))], "image/") {
		return false
	}
	key := "photo " + v + " " + p
	pic := api.phoneCache.Get(a.id, key)
	if pic == nil {
		size, err := a.Size(r.Context(), p)
		if err != nil {
			labErr(w, err)
			return true
		}
		if size > maxKept {
			return false
		}
		var b bytes.Buffer
		if err := a.Get(r.Context(), p, &b); err != nil {
			labErr(w, err)
			return true
		}
		pic = b.Bytes()
		api.phoneCache.Put(a.id, key, pic)
	}
	api.audit(r, auth.UserFrom(r.Context()).Username, serial, "lab", "Viewed "+p)
	viewHeaders(w.Header(), p)
	w.Header().Set("Content-Length", fmt.Sprint(len(pic)))
	w.Write(pic)
	return true
}

// ---- for the app on the phone ----

// thePhone is which phone is asking, by its secret.
func (api *API) thePhone(w http.ResponseWriter, r *http.Request) (int64, bool) {
	secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ps_")
	if ok {
		id, err := api.store.PhoneID(r.Context(), auth.HashToken("ps_"+secret))
		if err == nil {
			return id, true
		}
		if !errors.Is(err, store.ErrNotFound) {
			serverErr(w, err)
			return 0, false
		}
	}
	writeErr(w, http.StatusUnauthorized, "not a phone of this labhub")
	return 0, false
}

// POST /api/v1/phone/files/wait: what is there to do? Takes a while to answer "nothing".
func (api *API) phoneWait(w http.ResponseWriter, r *http.Request) {
	id, ok := api.thePhone(w, r)
	if !ok {
		return
	}
	var in struct{ Stop bool }
	if !readJSON(w, r, &in) {
		return
	}
	if in.Stop {
		api.phoneFiles.Stopped(id)
		writeJSON(w, http.StatusOK, map[string]string{})
		return
	}
	if j := api.phoneFiles.Wait(r.Context(), id, 25*time.Second); j != nil {
		writeJSON(w, http.StatusOK, j)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{})
}

func (api *API) phoneDone(w http.ResponseWriter, r *http.Request) {
	id, ok := api.thePhone(w, r)
	if !ok {
		return
	}
	var in phones.Reply
	if readJSON(w, r, &in) {
		api.phoneFiles.Done(id, r.PathValue("job"), in)
		writeJSON(w, http.StatusOK, map[string]string{})
	}
}

func (api *API) phoneSends(w http.ResponseWriter, r *http.Request) {
	id, ok := api.thePhone(w, r)
	if !ok {
		return
	}
	if err := api.phoneFiles.Take(id, r.PathValue("job"), r.Body, r.ContentLength); err != nil {
		writeErr(w, http.StatusConflict, "it isn't wanted any more")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{})
}

func (api *API) phoneGets(w http.ResponseWriter, r *http.Request) {
	id, ok := api.thePhone(w, r)
	if !ok {
		return
	}
	if err := api.phoneFiles.Give(id, r.PathValue("job"), w); err != nil {
		panic(http.ErrAbortHandler) // not a short file that looks whole
	}
}
