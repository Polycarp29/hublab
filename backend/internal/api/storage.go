package api

import (
	"net/http"

	"labhub/internal/auth"
	"labhub/internal/proto"
)

// storage: what can be cleared on a server.
func (api *API) storage(w http.ResponseWriter, r *http.Request) {
	api.ask(w, r, proto.FSReq{Op: proto.FSStorage, Overwrite: r.URL.Query().Get("again") == "1"})
}

func (api *API) usage(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	if !okPath(w, p) {
		return
	}
	api.ask(w, r, proto.FSReq{Op: proto.FSUsage, Path: p, Overwrite: r.URL.Query().Get("again") == "1"})
}

func (api *API) clearStorage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID    string `json:"id"`
		Label string `json:"label"` // for the audit log
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.ID == "" || len(in.ID) > 120 {
		writeErr(w, http.StatusBadRequest, "say what to clear")
		return
	}
	name, ok := api.controlAllowed(w, r)
	if !ok {
		return
	}
	_, err := api.gw.FS(r.Context(), name, proto.FSReq{Op: proto.FSClear, Unit: in.ID})
	what := "Clear " + in.ID
	if err != nil {
		what = "Failed: " + what + ": " + err.Error()
	}
	api.audit(r, auth.UserFrom(r.Context()).Username, name, "control", what)
	if err != nil {
		api.filesErr(w, name, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
