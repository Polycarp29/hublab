package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"labhub/internal/auth"
	"labhub/internal/proto"
	"labhub/internal/store"
)

// controlAllowed: ending programs is something a terminal could do too, so a
// server that allows those allows this.
func (api *API) controlAllowed(w http.ResponseWriter, r *http.Request) (string, bool) {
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
	if !row.HasCap("shell") {
		writeErr(w, http.StatusForbidden, "control is turned off for this server, as its terminal is")
		return "", false
	}
	feature := proto.FeatureControl
	if strings.Contains(r.URL.Path, "/containers") {
		feature = proto.FeatureContainers
	}
	if strings.Contains(r.URL.Path, "/storage") {
		feature = proto.FeatureStorage
	}
	if err := api.gw.Supports(name, feature); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return "", false
	}
	return name, true
}

func (api *API) ask(w http.ResponseWriter, r *http.Request, req proto.FSReq) {
	name, ok := api.controlAllowed(w, r)
	if !ok {
		return
	}
	b, err := api.gw.FS(r.Context(), name, req)
	if err != nil {
		api.filesErr(w, name, err)
		return
	}
	writeJSON(w, http.StatusOK, json.RawMessage(b))
}

func (api *API) getControl(w http.ResponseWriter, r *http.Request) {
	api.ask(w, r, proto.FSReq{Op: proto.FSControl})
}

func (api *API) listTasks(w http.ResponseWriter, r *http.Request) {
	api.ask(w, r, proto.FSReq{Op: proto.FSTasks})
}

func (api *API) listContainers(w http.ResponseWriter, r *http.Request) {
	api.ask(w, r, proto.FSReq{Op: proto.FSContainers})
}

func (api *API) containerStats(w http.ResponseWriter, r *http.Request) {
	api.ask(w, r, proto.FSReq{Op: proto.FSContainerStats})
}

func (api *API) containerLogs(w http.ResponseWriter, r *http.Request) {
	api.ask(w, r, proto.FSReq{Op: proto.FSContainerLogs, Unit: r.URL.Query().Get("container")})
}

func (api *API) controlContainer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Container string `json:"container"`
		Action    string `json:"action"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Container == "" || len(in.Container) > 128 || !slices.Contains([]string{"start", "stop", "restart"}, in.Action) {
		writeErr(w, http.StatusBadRequest, "say which container, and whether to start, stop or restart it")
		return
	}
	name, ok := api.controlAllowed(w, r)
	if !ok {
		return
	}
	_, err := api.gw.FSWait(r.Context(), name, proto.FSReq{Op: proto.FSContainerDo, Unit: in.Container, Action: in.Action}, 2*time.Minute)
	api.auditControl(r, name, fmt.Sprintf("%s container %q", in.Action, in.Container), err)
	if err != nil {
		api.filesErr(w, name, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (api *API) auditControl(r *http.Request, name, details string, err error) {
	if err != nil {
		details = "Failed: " + details + ": " + err.Error()
	}
	api.audit(r, auth.UserFrom(r.Context()).Username, name, "control", details)
}

func (api *API) endTask(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PID   int    `json:"pid"`
		Start uint64 `json:"start"`
		Name  string `json:"name"` // for the audit log
		Force bool   `json:"force"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.PID <= 1 || in.Start == 0 {
		writeErr(w, http.StatusBadRequest, "say which program")
		return
	}
	name, ok := api.controlAllowed(w, r)
	if !ok {
		return
	}
	b, err := api.gw.FS(r.Context(), name, proto.FSReq{Op: proto.FSTaskEnd, PID: in.PID, Start: in.Start, Overwrite: in.Force})
	what := "End program"
	if in.Force {
		what = "Force program to end"
	}
	if len(in.Name) > 64 {
		in.Name = in.Name[:64]
	}
	api.auditControl(r, name, fmt.Sprintf("%s: %q (number %d)", what, in.Name, in.PID), err)
	if err != nil {
		api.filesErr(w, name, err)
		return
	}
	writeJSON(w, http.StatusOK, json.RawMessage(b))
}

func (api *API) controlService(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Unit   string `json:"unit"`
		Action string `json:"action"`
		User   bool   `json:"user"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Unit == "" || len(in.Unit) > 200 || !slices.Contains([]string{"start", "stop", "restart"}, in.Action) {
		writeErr(w, http.StatusBadRequest, "say which service, and whether to start, stop or restart it")
		return
	}
	name, ok := api.controlAllowed(w, r)
	if !ok {
		return
	}
	_, err := api.gw.FSWait(r.Context(), name, proto.FSReq{Op: proto.FSServiceDo, Unit: in.Unit, Action: in.Action, UserUnit: in.User}, 2*time.Minute)
	api.auditControl(r, name, fmt.Sprintf("%s service %q", in.Action, in.Unit), err)
	if err != nil {
		api.filesErr(w, name, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
