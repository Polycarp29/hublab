package api

import (
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"path"
	"strings"

	"labhub/internal/agentgw"
	"labhub/internal/auth"
	"labhub/internal/proto"
	"labhub/internal/store"
)

// filesAllowed checks the server exists and lets people use its files.
func (api *API) filesAllowed(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := r.PathValue("name")
	row, err := api.store.GetServer(r.Context(), name)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "no such server")
		return "", false
	}
	if err != nil {
		serverErr(w, err)
		return "", false
	}
	if !hasCap(row.Caps, "files") {
		writeErr(w, http.StatusForbidden, "file access is turned off for this server")
		return "", false
	}
	return name, true
}

func (api *API) filesErr(w http.ResponseWriter, name string, err error) {
	var fe *agentgw.FSError
	switch {
	case errors.As(err, &fe):
		writeErr(w, fe.Code, fe.Msg)
	case errors.Is(err, agentgw.ErrOffline), errors.Is(err, agentgw.ErrNoFiles), errors.Is(err, agentgw.ErrNotWindows):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, agentgw.ErrTimeout):
		writeErr(w, http.StatusGatewayTimeout, err.Error())
	default:
		log.Printf("files on %s: %v", name, err)
		writeErr(w, http.StatusBadGateway, "the transfer was interrupted")
	}
}

func (api *API) auditFiles(r *http.Request, name, details string) {
	api.audit(r, auth.UserFrom(r.Context()).Username, name, "files", details)
}

// okPath accepts an absolute path without "..", so the audit log shows what was really touched.
func okPath(w http.ResponseWriter, p string) bool {
	if !strings.HasPrefix(p, "/") || strings.ContainsRune(p, 0) || path.Clean(p) != p {
		writeErr(w, http.StatusBadRequest, "a full path starting with / is required")
		return false
	}
	return true
}

func (api *API) listFiles(w http.ResponseWriter, r *http.Request) {
	name, ok := api.filesAllowed(w, r)
	if !ok {
		return
	}
	p := r.URL.Query().Get("path")
	if p != "" && !okPath(w, p) {
		return
	}
	out, err := api.gw.FS(r.Context(), name, proto.FSReq{Op: proto.FSList, Path: p})
	if err != nil {
		api.filesErr(w, name, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(out)
}

// change runs an operation that alters files and writes it to the audit log, failed or not.
func (api *API) change(w http.ResponseWriter, r *http.Request, name string, req proto.FSReq, what string) {
	if _, err := api.gw.FS(r.Context(), name, req); err != nil {
		api.auditFiles(r, name, "Failed: "+what+": "+err.Error())
		api.filesErr(w, name, err)
		return
	}
	api.auditFiles(r, name, what)
	w.WriteHeader(http.StatusNoContent)
}

func (api *API) makeFolder(w http.ResponseWriter, r *http.Request) {
	name, ok := api.filesAllowed(w, r)
	if !ok {
		return
	}
	var in struct{ Path string }
	if !readJSON(w, r, &in) || !okPath(w, in.Path) {
		return
	}
	api.change(w, r, name, proto.FSReq{Op: proto.FSMkdir, Path: in.Path}, "Create folder "+in.Path)
}

func (api *API) renameFile(w http.ResponseWriter, r *http.Request) {
	name, ok := api.filesAllowed(w, r)
	if !ok {
		return
	}
	var in struct{ Path, To string }
	if !readJSON(w, r, &in) || !okPath(w, in.Path) || !okPath(w, in.To) {
		return
	}
	api.change(w, r, name, proto.FSReq{Op: proto.FSRename, Path: in.Path, To: in.To}, "Rename "+in.Path+" to "+in.To)
}

func (api *API) deleteFile(w http.ResponseWriter, r *http.Request) {
	name, ok := api.filesAllowed(w, r)
	if !ok {
		return
	}
	p := r.URL.Query().Get("path")
	if !okPath(w, p) {
		return
	}
	api.change(w, r, name, proto.FSReq{Op: proto.FSDelete, Path: p}, "Delete "+p)
}

func (api *API) downloadFile(w http.ResponseWriter, r *http.Request) {
	name, ok := api.filesAllowed(w, r)
	if !ok {
		return
	}
	p := r.URL.Query().Get("path")
	if !okPath(w, p) {
		return
	}
	if r.URL.Query().Get("view") == "1" {
		api.viewFile(w, r, name, p)
		return
	}
	started := false
	err := api.gw.Download(r.Context(), name, p, func(size int64) io.Writer {
		started = true
		api.auditFiles(r, name, "Download "+p)
		h := w.Header()
		h.Set("Content-Type", "application/octet-stream") // never rendered in the browser
		h.Set("Content-Disposition", "attachment")
		if v := mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(p)}); v != "" {
			h.Set("Content-Disposition", v)
		}
		h.Set("Cache-Control", "no-store")
		if size >= 0 {
			h.Set("Content-Length", fmt.Sprint(size))
		}
		return w
	})
	if err == nil {
		return
	}
	if started {
		api.audit(r, auth.UserFrom(r.Context()).Username, name, "files", "Failed: download "+p+" was interrupted")
		panic(http.ErrAbortHandler) // the browser must see a failed download, not a short file
	}
	api.filesErr(w, name, err)
}

func (api *API) uploadFile(w http.ResponseWriter, r *http.Request) {
	name, ok := api.filesAllowed(w, r)
	if !ok {
		return
	}
	p := r.URL.Query().Get("path")
	if !okPath(w, p) {
		return
	}
	overwrite := r.URL.Query().Get("overwrite") == "1"
	what := "Upload " + p
	if overwrite {
		what += " (replacing)"
	}
	if err := api.gw.Upload(r.Context(), name, p, overwrite, r.ContentLength, r.Body); err != nil {
		api.auditFiles(r, name, "Failed: "+what)
		api.filesErr(w, name, err)
		return
	}
	api.auditFiles(r, name, what)
	w.WriteHeader(http.StatusNoContent)
}
