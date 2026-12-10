package api

import (
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"

	"labhub/internal/auth"
	"labhub/internal/store"
	"labhub/internal/syncjobs"
)

type syncView struct {
	ID           int64              `json:"id"`
	Name         string             `json:"name"`
	SrcServer    string             `json:"src_server"`
	SrcPath      string             `json:"src_path"`
	DstServer    string             `json:"dst_server"`
	DstPath      string             `json:"dst_path"`
	EveryMinutes int64              `json:"every_minutes"`
	File         string             `json:"file"` // "" = the whole folder
	Once         bool               `json:"once"` // deleted once it has worked
	Status       string             `json:"status"`
	Message      string             `json:"message"`
	FinishedAt   string             `json:"finished_at"` // RFC 3339, "" = never ran
	Run          *syncjobs.Progress `json:"run"`         // null when not running
}

func syncViewOf(j *store.SyncJob, running map[int64]syncjobs.Progress) syncView {
	v := syncView{ID: j.ID, Name: j.Name, SrcServer: j.SrcServer, SrcPath: j.SrcPath, DstServer: j.DstServer, DstPath: j.DstPath,
		EveryMinutes: j.EveryMinutes, File: j.File, Once: j.Once, Status: j.Status, Message: j.Message, FinishedAt: rfc3339(j.FinishedAt)}
	if p, ok := running[j.ID]; ok {
		v.Run = &p
	}
	return v
}

func (api *API) listSync(w http.ResponseWriter, r *http.Request) {
	running := api.sync.Running() // before the rows, so a run that just ended shows its result
	jobs, err := api.store.ListSyncJobs(r.Context())
	if err != nil {
		serverErr(w, err)
		return
	}
	out := make([]syncView, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, syncViewOf(j, running))
	}
	writeJSON(w, http.StatusOK, out)
}

// okEvery accepts "only when asked" or every 5 minutes to 30 days.
func okEvery(w http.ResponseWriter, m int64) bool {
	if m != 0 && (m < 5 || m > 43200) {
		writeErr(w, http.StatusBadRequest, "the schedule must be between 5 minutes and 30 days")
		return false
	}
	return true
}

func within(outer, inner string) bool {
	return outer == inner || outer == "/" || strings.HasPrefix(inner, outer+"/")
}

func (api *API) createSync(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name         string `json:"name"`
		SrcServer    string `json:"src_server"`
		SrcPath      string `json:"src_path"`
		DstServer    string `json:"dst_server"`
		DstPath      string `json:"dst_path"`
		EveryMinutes int64  `json:"every_minutes"`
		File         string `json:"file"`
		Once         bool   `json:"once"`
	}
	if !readJSON(w, r, &in) || !okEvery(w, in.EveryMinutes) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		writeErr(w, http.StatusBadRequest, "give the job a name of up to 80 characters")
		return
	}
	if !okPath(w, in.SrcPath) || !okPath(w, in.DstPath) {
		return
	}
	if in.File != "" && (in.File == "." || in.File == ".." || strings.ContainsAny(in.File, "/\x00")) {
		writeErr(w, http.StatusBadRequest, "that isn't the name of a file")
		return
	}
	if in.Once && in.EveryMinutes != 0 {
		writeErr(w, http.StatusBadRequest, "a one-off copy can't have a schedule")
		return
	}
	if in.File != "" {
		if in.SrcServer == in.DstServer && in.SrcPath == in.DstPath {
			writeErr(w, http.StatusBadRequest, "the file is already in that folder")
			return
		}
	} else if in.SrcServer == in.DstServer && (within(in.SrcPath, in.DstPath) || within(in.DstPath, in.SrcPath)) {
		writeErr(w, http.StatusBadRequest, "one folder is inside the other: choose two separate folders")
		return
	}
	for _, s := range []string{in.SrcServer, in.DstServer} {
		row, err := api.store.GetServer(r.Context(), s)
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusBadRequest, "choose both servers")
			return
		}
		if err != nil {
			serverErr(w, err)
			return
		}
		if !row.HasCap("sync") {
			writeErr(w, http.StatusForbidden, "sync is turned off for "+s)
			return
		}
	}
	user := auth.UserFrom(r.Context()).Username
	j, err := api.store.CreateSyncJob(r.Context(), store.SyncJob{Name: in.Name, SrcServer: in.SrcServer, SrcPath: in.SrcPath,
		DstServer: in.DstServer, DstPath: in.DstPath, EveryMinutes: in.EveryMinutes, File: in.File, Once: in.Once, CreatedBy: user})
	if err != nil {
		serverErr(w, err)
		return
	}
	api.audit(r, user, j.DstServer, "sync", "Created sync "+strconv.Quote(j.Name)+" from "+j.SrcServer+":"+path.Join(j.SrcPath, j.File)+" to "+j.DstServer+":"+j.DstPath)
	writeJSON(w, http.StatusCreated, syncViewOf(j, nil))
}

func (api *API) syncJob(w http.ResponseWriter, r *http.Request) *store.SyncJob {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	j, err := api.store.SyncJob(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "no such sync job")
		return nil
	}
	if err != nil {
		serverErr(w, err)
		return nil
	}
	return j
}

func (api *API) scheduleSync(w http.ResponseWriter, r *http.Request) {
	j := api.syncJob(w, r)
	var in struct {
		EveryMinutes int64 `json:"every_minutes"`
	}
	if j == nil || !readJSON(w, r, &in) || !okEvery(w, in.EveryMinutes) {
		return
	}
	if err := api.store.SetSyncSchedule(r.Context(), j.ID, in.EveryMinutes); err != nil {
		serverErr(w, err)
		return
	}
	api.audit(r, auth.UserFrom(r.Context()).Username, j.DstServer, "sync", "Changed the schedule of sync "+strconv.Quote(j.Name))
	w.WriteHeader(http.StatusNoContent)
}

func (api *API) deleteSync(w http.ResponseWriter, r *http.Request) {
	j := api.syncJob(w, r)
	if j == nil {
		return
	}
	api.sync.Stop(j.ID)
	if err := api.store.DeleteSyncJob(r.Context(), j.ID); err != nil {
		serverErr(w, err)
		return
	}
	api.audit(r, auth.UserFrom(r.Context()).Username, j.DstServer, "sync", "Deleted sync "+strconv.Quote(j.Name))
	w.WriteHeader(http.StatusNoContent)
}

func (api *API) runSync(w http.ResponseWriter, r *http.Request) {
	j := api.syncJob(w, r)
	if j == nil {
		return
	}
	if err := api.sync.Start(j.ID, auth.UserFrom(r.Context()).Username); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (api *API) stopSync(w http.ResponseWriter, r *http.Request) {
	if j := api.syncJob(w, r); j != nil {
		api.sync.Stop(j.ID)
		w.WriteHeader(http.StatusNoContent)
	}
}
