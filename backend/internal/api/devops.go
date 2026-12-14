package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"labhub/internal/auth"
	"labhub/internal/runner"
	"labhub/internal/store"
	"labhub/internal/uptime"
)

// ---- jobs: scripts and deployments ----

type runView struct {
	ID         int64  `json:"id"`
	Server     string `json:"server"`
	By         string `json:"by"` // "" = its schedule
	Status     string `json:"status"`
	Summary    string `json:"summary"`
	CommitFrom string `json:"commit_from"`
	CommitTo   string `json:"commit_to"`
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at"`
	Output     string `json:"output,omitempty"`
}

func viewRun(r store.Run) runView {
	return runView{r.ID, r.Server, r.By, r.Status, r.Summary, r.CommitFrom, r.CommitTo, rfc3339(r.StartedAt), rfc3339(r.FinishedAt), r.Output}
}

type jobView struct {
	ID        int64           `json:"id"`
	Kind      string          `json:"kind"`
	Name      string          `json:"name"`
	Servers   []string        `json:"servers"`
	Spec      json.RawMessage `json:"spec"`
	Schedule  string          `json:"schedule"`
	CreatedBy string          `json:"created_by"`
	EnvNames  []string        `json:"env_names"` // an app's settings, without their values
	Last      []runView       `json:"last"`      // the newest run on each server
}

func viewJob(j *store.Job) jobView {
	return jobView{ID: j.ID, Kind: j.Kind, Name: j.Name, Servers: runner.Servers(j), Spec: json.RawMessage(j.Spec), Schedule: j.Schedule, CreatedBy: j.CreatedBy, EnvNames: []string{}, Last: []runView{}}
}

func (api *API) listJobs(w http.ResponseWriter, r *http.Request) {
	jobs, err := api.store.Jobs(r.Context(), r.URL.Query().Get("kind"))
	var last []store.Run
	if err == nil {
		last, err = api.store.LastRuns(r.Context())
	}
	if err != nil {
		serverErr(w, err)
		return
	}
	out := make([]jobView, 0, len(jobs))
	for _, j := range jobs {
		v := viewJob(j)
		if env, err := api.runner.Env(j); err == nil {
			v.EnvNames = runner.EnvNames(env)
		}
		for _, l := range last {
			if l.JobID == j.ID {
				v.Last = append(v.Last, viewRun(l))
			}
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

// readJob takes a job from a request and checks it.
func (api *API) readJob(w http.ResponseWriter, r *http.Request, kind string) (store.Job, bool) {
	var in struct {
		Kind     string          `json:"kind"`
		Name     string          `json:"name"`
		Servers  []string        `json:"servers"`
		Spec     json.RawMessage `json:"spec"`
		Schedule string          `json:"schedule"`
	}
	bad := func(msg string) (store.Job, bool) {
		writeErr(w, http.StatusBadRequest, msg)
		return store.Job{}, false
	}
	if !readJSON(w, r, &in) {
		return store.Job{}, false
	}
	if kind == "" {
		kind = in.Kind
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		return bad("give it a name of up to 80 characters")
	}
	if err := runner.CheckSchedule(in.Schedule); err != nil {
		return bad(err.Error())
	}
	slices.Sort(in.Servers)
	in.Servers = slices.Compact(in.Servers)
	if len(in.Servers) == 0 {
		return bad("choose a server")
	}
	for _, s := range in.Servers {
		row, err := api.store.GetServer(r.Context(), s)
		if err != nil {
			return bad("there is no server named " + s)
		}
		if !row.HasCap("shell") {
			writeErr(w, http.StatusForbidden, "the terminal of "+s+" is turned off, so nothing can be run on it")
			return store.Job{}, false
		}
	}
	var spec any
	switch kind {
	case runner.KindScript:
		var s runner.Script
		if json.Unmarshal(in.Spec, &s) != nil || strings.TrimSpace(s.Text) == "" {
			return bad("write the commands to run")
		}
		if len(s.Text) > 64<<10 || strings.ContainsRune(s.Text, 0) {
			return bad("that is too long; put it in a file on the server and run that")
		}
		s.Text = strings.ReplaceAll(s.Text, "\r\n", "\n")
		spec = s
	case runner.KindDeploy:
		var d runner.Deploy
		if json.Unmarshal(in.Spec, &d) != nil {
			return bad("that isn't a project")
		}
		if err := d.Check(); err != nil {
			return bad(err.Error())
		}
		if len(in.Servers) != 1 {
			return bad("a project is on one server")
		}
		if d.Source == runner.FromFolder {
			row, err := api.store.GetServer(r.Context(), d.FromServer)
			if err != nil {
				return bad("there is no server named " + d.FromServer)
			}
			if !row.HasCap("shell") {
				return bad("the terminal of " + d.FromServer + " is turned off, so its code can't be read")
			}
		}
		spec = d
	default:
		return bad("that isn't something labhub can run")
	}
	b, _ := json.Marshal(spec)
	return store.Job{Kind: kind, Name: in.Name, Servers: strings.Join(in.Servers, ","), Spec: string(b), Schedule: in.Schedule, CreatedBy: auth.UserFrom(r.Context()).Username}, true
}

func (api *API) createJob(w http.ResponseWriter, r *http.Request) {
	j, ok := api.readJob(w, r, "")
	if !ok {
		return
	}
	made, err := api.store.CreateJob(r.Context(), j)
	if err != nil {
		serverErr(w, err)
		return
	}
	api.audit(r, j.CreatedBy, "", j.Kind, "Created "+strconv.Quote(j.Name)+" for "+j.Servers)
	writeJSON(w, http.StatusCreated, viewJob(made))
}

func (api *API) job(w http.ResponseWriter, r *http.Request) *store.Job {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	j, err := api.store.Job(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "that no longer exists")
		return nil
	}
	if err != nil {
		serverErr(w, err)
		return nil
	}
	return j
}

func (api *API) updateJob(w http.ResponseWriter, r *http.Request) {
	old := api.job(w, r)
	if old == nil {
		return
	}
	j, ok := api.readJob(w, r, old.Kind)
	if !ok {
		return
	}
	j.ID = old.ID
	if j.Kind == runner.KindDeploy {
		// These decide where an app and its data are: changing them would leave those behind.
		var was, now runner.Deploy
		json.Unmarshal([]byte(old.Spec), &was)
		json.Unmarshal([]byte(j.Spec), &now)
		if (was.Source == runner.FromPlace) != (now.Source == runner.FromPlace) || was.Project != now.Project || was.Source != runner.FromPlace && old.Servers != j.Servers {
			writeErr(w, http.StatusBadRequest, "to move an app to another server or Docker project, add it as a new one")
			return
		}
	}
	err := api.store.UpdateJob(r.Context(), j)
	if err == nil && j.Schedule != old.Schedule { // a new schedule counts from now
		err = api.store.JobStarted(r.Context(), j.ID, time.Now())
	}
	if err != nil {
		serverErr(w, err)
		return
	}
	api.audit(r, j.CreatedBy, "", j.Kind, "Changed "+strconv.Quote(j.Name))
	w.WriteHeader(http.StatusNoContent)
}

func (api *API) deleteJob(w http.ResponseWriter, r *http.Request) {
	j := api.job(w, r)
	if j == nil {
		return
	}
	api.runner.StopJob(j.ID)
	if r.URL.Query().Get("takedown") == "1" {
		if err := api.runner.TakeDown(r.Context(), j); err != nil {
			writeErr(w, http.StatusConflict, "it could not be taken down: "+err.Error())
			return
		}
	}
	if err := api.store.DeleteJob(r.Context(), j.ID); err != nil {
		serverErr(w, err)
		return
	}
	api.audit(r, auth.UserFrom(r.Context()).Username, "", j.Kind, "Deleted "+strconv.Quote(j.Name))
	w.WriteHeader(http.StatusNoContent)
}

// getEnv shows an app's settings, secrets and all: only when asked, and on record.
func (api *API) getEnv(w http.ResponseWriter, r *http.Request) {
	j := api.job(w, r)
	if j == nil {
		return
	}
	env, err := api.runner.Env(j)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	api.audit(r, auth.UserFrom(r.Context()).Username, j.Servers, j.Kind, "Looked at the settings of "+strconv.Quote(j.Name))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"env": env})
}

func (api *API) putEnv(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Env string `json:"env"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Env = strings.ReplaceAll(in.Env, "\r\n", "\n")
	if err := runner.CheckEnv(in.Env); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	j := api.job(w, r)
	if j == nil {
		return
	}
	if err := api.runner.SetEnv(r.Context(), j, in.Env); err != nil {
		serverErr(w, err)
		return
	}
	api.audit(r, auth.UserFrom(r.Context()).Username, j.Servers, j.Kind, "Changed the settings of "+strconv.Quote(j.Name))
	w.WriteHeader(http.StatusNoContent)
}

// gitInfo tells what a folder on a server would deploy.
func (api *API) gitInfo(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if !okPath(w, q.Get("path")) {
		return
	}
	g, err := api.runner.Look(r.Context(), r.PathValue("name"), q.Get("path"), q.Get("branch"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (api *API) runJob(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Commit string `json:"commit"` // a project: go back to this
	}
	if !readJSON(w, r, &in) {
		return
	}
	j := api.job(w, r)
	if j == nil {
		return
	}
	ids, err := api.runner.Start(j, auth.UserFrom(r.Context()).Username, in.Commit, false)
	if errors.Is(err, runner.ErrRunning) {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"runs": ids})
}

func (api *API) listRuns(w http.ResponseWriter, r *http.Request) {
	j := api.job(w, r)
	if j == nil {
		return
	}
	runs, err := api.store.Runs(r.Context(), j.ID)
	if err != nil {
		serverErr(w, err)
		return
	}
	out := make([]runView, 0, len(runs))
	for _, x := range runs {
		out = append(out, viewRun(x))
	}
	writeJSON(w, http.StatusOK, out)
}

func (api *API) getRun(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	live, running := api.runner.Output(id) // first, in case it ends meanwhile
	run, err := api.store.Run(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "that no longer exists")
		return
	}
	if err != nil {
		serverErr(w, err)
		return
	}
	if running && run.Status == "running" {
		run.Output = live
	}
	writeJSON(w, http.StatusOK, viewRun(run))
}

func (api *API) stopRun(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if !api.runner.Stop(id) {
		writeErr(w, http.StatusConflict, "it isn't running")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- uptime ----

func (api *API) listChecks(w http.ResponseWriter, r *http.Request) {
	list, err := api.store.Checks(r.Context())
	if err != nil {
		serverErr(w, err)
		return
	}
	type view struct {
		ID       int64   `json:"id"`
		Name     string  `json:"name"`
		Target   string  `json:"target"`
		Keyword  string  `json:"keyword"`
		Insecure bool    `json:"insecure"`
		Every    int64   `json:"every"`
		Paused   bool    `json:"paused"`
		State    string  `json:"state"` // up, down, slow to fail ("unsure"), unknown
		Msg      string  `json:"msg"`
		MS       int64   `json:"ms"`
		At       string  `json:"at"`
		Since    string  `json:"since"`
		CertEnds string  `json:"cert_ends"`
		Day      float64 `json:"day"`   // percent up; -1 = not known
		Month    float64 `json:"month"` // of the last 30 days
		Bars     []bar   `json:"bars"`  // the last 24 hours, by half hour
	}
	now := time.Now()
	out := make([]view, 0, len(list))
	for _, c := range list {
		s := api.uptime.State(c.ID)
		v := view{ID: c.ID, Name: c.Name, Target: c.Target, Keyword: c.Keyword, Insecure: c.Insecure, Every: c.Every, Paused: c.Paused, State: "unknown", Msg: s.Msg, MS: s.Took.Milliseconds()}
		if !s.At.IsZero() {
			v.At, v.Since = s.At.UTC().Format(time.RFC3339), s.Since.UTC().Format(time.RFC3339)
			switch {
			case s.OK:
				v.State = "up"
			case s.Down():
				v.State = "down"
			default:
				v.State = "unsure"
			}
		}
		if !s.Cert.IsZero() {
			v.CertEnds = s.Cert.UTC().Format(time.RFC3339)
		}
		day, err1 := api.store.CheckHistory(r.Context(), c.ID, now.Add(-24*time.Hour), 1800)
		month, err2 := api.store.CheckHistory(r.Context(), c.ID, now.Add(-30*24*time.Hour), 1<<40)
		if err := errors.Join(err1, err2); err != nil {
			serverErr(w, err)
			return
		}
		v.Day, v.Month = percentUp(day), percentUp(month)
		v.Bars = []bar{}
		first := now.Unix()/1800*1800 - 47*1800
		for i := range int64(48) {
			b := bar{T: first + i*1800, Up: -1}
			for _, p := range day {
				if p.T == b.T {
					b.Up = percentUp([]store.CheckPoint{p})
					if p.Good > 0 {
						b.MS = p.MS / p.Good
					}
				}
			}
			v.Bars = append(v.Bars, b)
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

type bar struct {
	T  int64   `json:"t"`
	Up float64 `json:"up"` // percent; -1 = not known
	MS int64   `json:"ms"`
}

func percentUp(list []store.CheckPoint) float64 {
	var good, all int64
	for _, p := range list {
		good += p.Good
		all += p.Good + p.Bad
	}
	if all == 0 {
		return -1
	}
	return float64(int64(float64(good)/float64(all)*100000)) / 1000
}

func (api *API) saveCheck(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name     string `json:"name"`
		Target   string `json:"target"`
		Keyword  string `json:"keyword"`
		Insecure bool   `json:"insecure"`
		Every    int64  `json:"every"`
		Paused   bool   `json:"paused"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Name, in.Target = strings.TrimSpace(in.Name), strings.TrimSpace(in.Target)
	if err := uptime.Valid(in.Target); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.Name == "" || len(in.Name) > 80 || len(in.Keyword) > 200 || in.Every < 30 || in.Every > 86400 {
		writeErr(w, http.StatusBadRequest, "give it a name, and look every 30 seconds to once a day")
		return
	}
	user := auth.UserFrom(r.Context()).Username
	c := store.Check{Name: in.Name, Target: in.Target, Keyword: in.Keyword, Insecure: in.Insecure, Every: in.Every, Paused: in.Paused, CreatedBy: user}
	what := "Added"
	if p := r.PathValue("id"); p != "" {
		c.ID, _ = strconv.ParseInt(p, 10, 64)
		list, err := api.store.Checks(r.Context())
		if err != nil || !slices.ContainsFunc(list, func(x store.Check) bool { return x.ID == c.ID }) {
			writeErr(w, http.StatusNotFound, "that no longer exists")
			return
		}
		what = "Changed"
	}
	id, err := api.store.SaveCheck(r.Context(), c)
	if err != nil {
		serverErr(w, err)
		return
	}
	api.uptime.Reset(id)
	api.audit(r, user, "", "uptime", what+" the check of "+c.Target)
	w.WriteHeader(http.StatusNoContent)
}

func (api *API) deleteCheck(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := api.store.DeleteCheck(r.Context(), id); err != nil {
		serverErr(w, err)
		return
	}
	api.audit(r, auth.UserFrom(r.Context()).Username, "", "uptime", "Removed a check")
	w.WriteHeader(http.StatusNoContent)
}

// ---- history ----

func (api *API) history(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days != 1 && days != 7 && days != 30 && days != 90 {
		writeErr(w, http.StatusBadRequest, "1, 7, 30 or 90 days")
		return
	}
	step := int64(days) * 86400 / 288 / 300 * 300 // at most some 300 points
	list, err := api.store.MetricHistory(r.Context(), r.PathValue("name"), time.Now().AddDate(0, 0, -days), max(step, 300))
	if err != nil {
		serverErr(w, err)
		return
	}
	type series struct {
		T    []int64   `json:"t"`
		CPU  []float64 `json:"cpu"`
		Mem  []float64 `json:"mem"`
		Disk []float64 `json:"disk"`
		Rx   []float64 `json:"rx"`
		Tx   []float64 `json:"tx"`
	}
	out := series{[]int64{}, []float64{}, []float64{}, []float64{}, []float64{}, []float64{}}
	tidy := func(f float64) float64 { return float64(int64(f*10+.5)) / 10 }
	for _, m := range list {
		out.T = append(out.T, m.T)
		out.CPU = append(out.CPU, tidy(m.CPU))
		out.Mem = append(out.Mem, tidy(m.Mem))
		out.Disk = append(out.Disk, tidy(m.Disk))
		out.Rx = append(out.Rx, tidy(m.Rx))
		out.Tx = append(out.Tx, tidy(m.Tx))
	}
	writeJSON(w, http.StatusOK, out)
}
