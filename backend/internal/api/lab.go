package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"labhub/internal/auth"
	"labhub/internal/lab"
	"labhub/internal/phones"
)

// App lab: developing on phones and emulators through adb. Owners only, as
// this is full use of a device.

// SetLab says who works with the devices. Call before Handler.
// SetPhoneCache says where to keep what was seen of phones. Call before Handler.
func (api *API) SetPhoneCache(c *phones.Cache) { api.phoneCache = c }

func (api *API) SetLab(l *lab.Lab) { api.lab = l }

func (api *API) labRoutes(mux *http.ServeMux) {
	own := func(pattern string, f http.HandlerFunc) { mux.Handle(pattern, api.auth.Require("owner", f)) }
	own("GET /api/v1/lab", api.labDevices)
	own("POST /api/v1/lab/pair", api.labPair)
	own("POST /api/v1/lab/connect", api.labConnect)
	own("POST /api/v1/lab/emulator", api.labEmulator)
	own("POST /api/v1/lab/{serial}/disconnect", api.labDisconnect)
	own("GET /api/v1/lab/{serial}/live", api.labLive)
	own("GET /api/v1/lab/{serial}/screen", api.labScreen)
	own("POST /api/v1/lab/{serial}/input", api.labInput)
	own("POST /api/v1/lab/{serial}/scan", api.labScan)
	own("POST /api/v1/lab/{serial}/dismiss", api.labDismiss)
	own("GET /api/v1/lab/{serial}/logs", api.labLogs)
	own("POST /api/v1/lab/{serial}/app", api.labApp)
	own("POST /api/v1/lab/{serial}/install", api.labInstall)
	own("PUT /api/v1/lab/{serial}/apk/files/content", api.labUploadApp)
	own("GET /api/v1/lab/{serial}/files", api.labFiles)
	own("DELETE /api/v1/lab/{serial}/files", api.labDelete)
	own("GET /api/v1/lab/{serial}/files/content", api.labDownload)
	own("GET /api/v1/lab/{serial}/media", api.labMedia)
	own("GET /api/v1/lab/{serial}/thumb", api.labThumb)
	own("PUT /api/v1/lab/{serial}/files/content", api.labUpload)
	own("POST /api/v1/lab/{serial}/transfer", api.labTransfer)
}

func labErr(w http.ResponseWriter, err error) {
	code := http.StatusBadGateway
	switch {
	case errors.Is(err, lab.ErrNoDevice), errors.Is(err, phones.ErrNotShared):
		code = http.StatusGone
	case errors.Is(err, lab.ErrPath):
		code = http.StatusBadRequest
	case errors.Is(err, lab.ErrExists), errors.Is(err, lab.ErrNoADB):
		code = http.StatusConflict
	}
	writeErr(w, code, err.Error())
}

// labDone answers with nothing, or with what went wrong, and notes it in the audit log if what isn't "".
func (api *API) labDone(w http.ResponseWriter, r *http.Request, what string, err error) {
	if what != "" {
		if err != nil {
			what = "Failed: " + what + ": " + err.Error()
		}
		api.audit(r, auth.UserFrom(r.Context()).Username, r.PathValue("serial"), "lab", what)
	}
	if err != nil {
		labErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (api *API) labDevices(w http.ResponseWriter, r *http.Request) {
	list, err := api.lab.Devices(r.Context())
	if errors.Is(err, lab.ErrNoADB) {
		writeJSON(w, http.StatusOK, map[string]any{"adb": false, "devices": []any{}, "emulators": []any{}})
		return
	}
	if err != nil {
		labErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"adb": true, "devices": list, "emulators": api.lab.Emulators(r.Context())})
}

func (api *API) labPair(w http.ResponseWriter, r *http.Request) {
	var in struct{ Address, Code string }
	if readJSON(w, r, &in) {
		api.labDone(w, r, "Paired with a device at "+in.Address, api.lab.Pair(r.Context(), in.Address, in.Code))
	}
}

func (api *API) labConnect(w http.ResponseWriter, r *http.Request) {
	var in struct{ Address string }
	if readJSON(w, r, &in) {
		api.labDone(w, r, "Connected to a device at "+in.Address, api.lab.Connect(r.Context(), in.Address))
	}
}

func (api *API) labDisconnect(w http.ResponseWriter, r *http.Request) {
	api.labDone(w, r, "Disconnected the device", api.lab.Disconnect(r.Context(), r.PathValue("serial")))
}

func (api *API) labEmulator(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string
		Stop bool
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Stop {
		api.labDone(w, r, "Stopped the emulator "+in.Name, api.lab.StopEmulator(in.Name))
		return
	}
	api.labDone(w, r, "Started the emulator "+in.Name, api.lab.StartEmulator(r.Context(), in.Name))
}

func (api *API) labLive(w http.ResponseWriter, r *http.Request) {
	v, err := api.lab.Live(r.Context(), r.PathValue("serial"))
	if err != nil {
		labErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (api *API) labScreen(w http.ResponseWriter, r *http.Request) {
	b, err := api.lab.Screen(r.Context(), r.PathValue("serial"))
	if err != nil {
		labErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b)
}

func (api *API) labInput(w http.ResponseWriter, r *http.Request) {
	var in lab.Input
	if readJSON(w, r, &in) {
		api.labDone(w, r, "", api.lab.Input(r.Context(), r.PathValue("serial"), in))
	}
}

func (api *API) labScan(w http.ResponseWriter, r *http.Request) {
	var in struct{ Stop bool }
	if !readJSON(w, r, &in) {
		return
	}
	if in.Stop {
		api.lab.StopScan(r.PathValue("serial"))
		w.WriteHeader(http.StatusNoContent)
		return
	}
	api.labDone(w, r, "Looked for harmful files and apps", api.lab.StartScan(r.Context(), r.PathValue("serial")))
}

func (api *API) labDismiss(w http.ResponseWriter, r *http.Request) {
	var in struct{ Key string }
	if readJSON(w, r, &in) {
		api.lab.Dismiss(r.PathValue("serial"), in.Key)
		api.labDone(w, r, "Said this is fine: "+in.Key, nil)
	}
}

func (api *API) labLogs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	text, err := api.lab.Logs(r.Context(), r.PathValue("serial"), q.Get("app"), q.Get("level"))
	if err != nil {
		labErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, text)
}

func (api *API) labApp(w http.ResponseWriter, r *http.Request) {
	var in struct{ ID, Action string }
	if readJSON(w, r, &in) {
		api.labDone(w, r, "App "+in.ID+": "+in.Action, api.lab.App(r.Context(), r.PathValue("serial"), in.ID, in.Action))
	}
}

// ---- files and apps, from and to servers ----

// labServer checks that a server lets people use its files.
func (api *API) labServer(w http.ResponseWriter, r *http.Request, name, p string) bool {
	row, err := api.store.GetServer(r.Context(), name)
	if err != nil || !hasCap(row.Caps, "files") {
		writeErr(w, http.StatusForbidden, "file access is turned off for that server")
		return false
	}
	return okPath(w, p)
}

const maxApp = 2 << 30

// withTemp gives f a new file to fill, and the install its name.
func (api *API) labInstallFrom(w http.ResponseWriter, r *http.Request, what string, fill func(io.Writer) error) {
	dir, err := os.MkdirTemp("", "labhub-app-")
	if err != nil {
		serverErr(w, err)
		return
	}
	defer os.RemoveAll(dir)
	name := filepath.Join(dir, "app.apk")
	f, err := os.Create(name)
	if err == nil {
		err = fill(f)
		err = errors.Join(err, f.Close())
	}
	if err == nil {
		err = api.lab.Install(r.Context(), r.PathValue("serial"), name)
	}
	api.labDone(w, r, "Installed "+what, err)
}

func (api *API) labInstall(w http.ResponseWriter, r *http.Request) {
	var in struct{ Server, Path string }
	if !readJSON(w, r, &in) || !api.labServer(w, r, in.Server, in.Path) {
		return
	}
	if !strings.EqualFold(path.Ext(in.Path), ".apk") {
		writeErr(w, http.StatusBadRequest, "choose a file that ends in .apk")
		return
	}
	api.auditFiles(r, in.Server, "Download "+in.Path+" for a phone")
	api.labInstallFrom(w, r, in.Path+" from "+in.Server, func(f io.Writer) error {
		return api.gw.Download(r.Context(), in.Server, in.Path, func(int64) io.Writer { return f })
	})
}

func (api *API) labUploadApp(w http.ResponseWriter, r *http.Request) {
	api.labInstallFrom(w, r, "an app from the browser", func(f io.Writer) error {
		_, err := io.Copy(f, http.MaxBytesReader(w, r.Body, maxApp))
		return err
	})
}

func (api *API) labFiles(w http.ResponseWriter, r *http.Request) {
	list, err := api.storageOf(r.PathValue("serial")).Files(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		labErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (api *API) labDelete(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	api.labDone(w, r, "Deleted "+p, api.storageOf(r.PathValue("serial")).Delete(r.Context(), p))
}

func (api *API) labDownload(w http.ResponseWriter, r *http.Request) {
	serial, p := r.PathValue("serial"), r.URL.Query().Get("path")
	if r.URL.Query().Get("view") == "1" {
		api.labView(w, r, serial, p)
		return
	}
	size, err := api.storageOf(serial).Size(r.Context(), p)
	if err != nil {
		labErr(w, err)
		return
	}
	api.audit(r, auth.UserFrom(r.Context()).Username, serial, "lab", "Downloaded "+p)
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", "attachment")
	if v := mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(p)}); v != "" {
		h.Set("Content-Disposition", v)
	}
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", fmt.Sprint(size))
	if err := api.storageOf(serial).Get(r.Context(), p, w); err != nil {
		panic(http.ErrAbortHandler) // not a short file that looks whole
	}
}

func (api *API) labUpload(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p := q.Get("path")
	api.labDone(w, r, "Uploaded "+p, api.storageOf(r.PathValue("serial")).Put(r.Context(), p, r.Body, r.ContentLength, q.Get("overwrite") == "1"))
}

// labTransfer copies a file between a phone and a server.
func (api *API) labTransfer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Server, Path string // there
		Phone        string // the file on the phone
		ToPhone      bool   `json:"to_phone"`
		Overwrite    bool
	}
	if !readJSON(w, r, &in) || !api.labServer(w, r, in.Server, in.Path) {
		return
	}
	serial := r.PathValue("serial")
	phone := api.storageOf(serial)
	// Both ends stop if one does.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	pr, pw := io.Pipe()
	if in.ToPhone {
		done := make(chan error, 1)
		size := make(chan int64, 1)
		go func() {
			err := api.gw.Download(ctx, in.Server, in.Path, func(n int64) io.Writer { size <- n; return pw })
			pw.CloseWithError(err)
			done <- err
		}()
		var err error
		select {
		case n := <-size:
			err = phone.Put(ctx, in.Phone, pr, n, in.Overwrite)
			pr.CloseWithError(cmpErr(err, io.ErrClosedPipe))
			cancel()
			if e := <-done; err == nil && e != nil && !errors.Is(e, context.Canceled) {
				err = e
			}
		case err = <-done:
		}
		api.auditFiles(r, in.Server, "Copy "+in.Path+" to the phone "+serial)
		api.labDone(w, r, "Copied "+in.Path+" from "+in.Server+" to "+in.Phone, err)
		return
	}
	size, err := phone.Size(ctx, in.Phone)
	if err == nil {
		go func() { pw.CloseWithError(phone.Get(ctx, in.Phone, pw)) }()
		err = api.gw.Upload(ctx, in.Server, in.Path, in.Overwrite, size, pr)
		pr.Close()
	}
	api.auditFiles(r, in.Server, "Copy "+in.Phone+" from the phone "+serial+" to "+in.Path)
	if err != nil && strings.Contains(err.Error(), "already exists") {
		err = lab.ErrExists
	}
	api.labDone(w, r, "Copied "+in.Phone+" to "+in.Server+":"+in.Path, err)
}

func cmpErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}
