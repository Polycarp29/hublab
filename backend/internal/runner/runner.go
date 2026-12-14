// Package runner runs scripts on servers, and deploys projects, now or on a schedule.
package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"labhub/internal/agentgw"
	"labhub/internal/proto"
	"labhub/internal/secret"
	"labhub/internal/store"
)

const (
	KindScript = "script"
	KindDeploy = "deploy"

	keepOutput = 256 << 10
	autoEvery  = 5 * time.Minute // how often to look for something new to deploy
)

var ErrRunning = errors.New("it is already running")

type Manager struct {
	st  *store.Store
	gw  *agentgw.Gateway
	box *secret.Box
	ctx context.Context
	wg  sync.WaitGroup

	mu     sync.Mutex
	runs   map[int64]*run      // by run
	busy   map[string]bool     // job@server
	looked map[int64]time.Time // when each project was last checked for news
}

type run struct {
	store.Run
	mu      sync.Mutex
	out     string
	env     string // to hide in out
	stopped bool
	cancel  context.CancelFunc
}

func New(ctx context.Context, st *store.Store, gw *agentgw.Gateway, box *secret.Box) (*Manager, error) {
	m := &Manager{st: st, gw: gw, box: box, ctx: ctx, runs: map[int64]*run{}, busy: map[string]bool{}, looked: map[int64]time.Time{}}
	if err := st.InterruptRuns(ctx); err != nil {
		return nil, err
	}
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				m.schedule(now)
			}
		}
	}()
	return m, nil
}

func (m *Manager) Wait() { m.wg.Wait() }

func Servers(j *store.Job) []string {
	return slices.DeleteFunc(strings.Split(j.Servers, ","), func(s string) bool { return s == "" })
}

func (m *Manager) schedule(now time.Time) {
	jobs, err := m.st.Jobs(m.ctx, "")
	if err != nil {
		log.Printf("jobs: %v", err)
		return
	}
	for _, j := range jobs {
		if j.Schedule != "" && due(j.Schedule, time.Unix(j.StartedAt, 0), now) {
			if err := m.st.JobStarted(m.ctx, j.ID, now); err != nil {
				log.Printf("jobs: %v", err)
				continue
			}
			m.Start(j, "", "", false)
		}
		if j.Kind != KindDeploy {
			continue
		}
		var d Deploy
		if json.Unmarshal([]byte(j.Spec), &d) != nil || !d.Auto || now.Sub(m.looked[j.ID]) < autoEvery {
			continue
		}
		if s := Servers(j); len(s) > 0 && m.ready(s[0]) == nil {
			m.looked[j.ID] = now
			if d.Source == FromFolder && !m.news(j, d) {
				continue
			}
			m.Start(j, "", "", true)
		}
	}
}

// news: an app's folder has a version that wasn't tried yet.
func (m *Manager) news(j *store.Job, d Deploy) bool {
	g, err := m.Look(m.ctx, d.FromServer, d.Folder, d.Branch)
	if err != nil {
		return false // the laptop is off, perhaps
	}
	runs, err := m.st.Runs(m.ctx, j.ID)
	if err != nil {
		return false
	}
	for _, r := range runs {
		if r.CommitTo != "" {
			return r.CommitTo != g.Commit // the newest
		}
	}
	return true
}

// ready reports why nothing can run on a server now, or nil.
func (m *Manager) ready(server string) error {
	row, err := m.st.GetServer(m.ctx, server)
	if err != nil {
		return errors.New("this server was removed")
	}
	if !row.HasCap("shell") {
		return errors.New("its terminal is turned off, so nothing can be run on it")
	}
	return m.gw.Supports(server, proto.FeatureRuns)
}

// Start runs a job on its servers. by is who asked ("" = its schedule); to is
// a commit for a project to go back to; quiet only leaves a trace if there
// was something to do.
func (m *Manager) Start(j *store.Job, by, to string, quiet bool) ([]int64, error) {
	var text, env string
	var app *Deploy
	switch j.Kind {
	case KindScript:
		var s Script
		if err := json.Unmarshal([]byte(j.Spec), &s); err != nil {
			return nil, err
		}
		text = s.Text
	case KindDeploy:
		var d Deploy
		if err := json.Unmarshal([]byte(j.Spec), &d); err != nil {
			return nil, err
		}
		if to != "" && !commitID.MatchString(to) {
			return nil, errors.New("that isn't a version")
		}
		if d.Source == FromPlace {
			text = d.script(to, quiet)
			break
		}
		app = &d
		var err error
		if env, err = m.Env(j); err != nil {
			return nil, err
		}
	}
	var ids []int64
	for _, server := range Servers(j) {
		key := fmt.Sprintf("%d@%s", j.ID, server)
		m.mu.Lock()
		if m.busy[key] {
			m.mu.Unlock()
			continue
		}
		m.busy[key] = true
		m.mu.Unlock()
		id, err := m.st.AddRun(m.ctx, store.Run{JobID: j.ID, Server: server, By: by})
		if err != nil {
			m.mu.Lock()
			delete(m.busy, key)
			m.mu.Unlock()
			return ids, err
		}
		ids = append(ids, id)
		ctx, cancel := context.WithCancel(m.ctx)
		r := &run{Run: store.Run{ID: id, JobID: j.ID, Server: server, By: by}, cancel: cancel, env: env}
		m.mu.Lock()
		m.runs[id] = r
		m.mu.Unlock()
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			defer cancel()
			script := func() (string, error) { return text, nil }
			if app != nil {
				script = func() (string, error) { return m.prepareApp(ctx, j, *app, r, to, quiet, env) }
			}
			m.follow(ctx, j, r, script)
			m.mu.Lock()
			delete(m.runs, id)
			delete(m.busy, key)
			m.mu.Unlock()
		}()
	}
	if len(ids) == 0 {
		return nil, ErrRunning
	}
	return ids, nil
}

var commits = regexp.MustCompile(`(?m)^labhub-commits ([0-9a-f]{40}) ([0-9a-f]{40})$`)

func (m *Manager) follow(ctx context.Context, j *store.Job, r *run, script func() (string, error)) {
	var state proto.RunState
	text, err := script()
	if err == nil {
		state, err = m.carryOut(ctx, r, text)
	}
	save := context.WithoutCancel(ctx)
	res := r.Run
	r.mu.Lock()
	stopped := r.stopped
	res.Output = mask(r.out, r.env)
	r.mu.Unlock()
	switch {
	case m.ctx.Err() != nil:
		return // InterruptRuns will see to it when the hub starts again
	case stopped:
		res.Status, res.Summary = "stopped", "Stopped"
	case err != nil:
		res.Status, res.Summary = "failed", err.Error()
	case j.Kind == KindDeploy && state.Exit == exitNothing:
		m.st.DeleteRun(save, r.ID)
		return
	case state.Exit == 0:
		res.Status, res.Summary = "ok", "Finished"
	case j.Kind == KindDeploy && state.Exit == exitUndone:
		res.Status, res.Summary = "failed", "The new version didn't work; the previous one is running again"
	default:
		res.Status, res.Summary = "failed", fmt.Sprintf("Ended with error %d", state.Exit)
		if i := strings.LastIndex(res.Output, "labhub: "); j.Kind == KindDeploy && i >= 0 {
			line, _, _ := strings.Cut(res.Output[i+len("labhub: "):], "\n")
			res.Summary = line
		}
		if state.Note != "" && state.Note != "stopped" {
			res.Summary = "Stopped: " + state.Note
		}
	}
	if c := commits.FindStringSubmatch(res.Output); c != nil {
		res.CommitFrom, res.CommitTo = c[1], c[2]
		if res.Status == "ok" && c[1] == c[2] && j.Kind == KindDeploy {
			res.Summary = "Started again: there was nothing new"
		} else if res.Status == "ok" {
			res.Summary = "Deployed " + c[2][:7]
		}
	}
	if err := m.st.FinishRun(save, res); err != nil {
		log.Printf("jobs: %v", err)
	}
	who := r.By
	if who == "" {
		who = "system"
	}
	what := "Ran"
	if j.Kind == KindDeploy {
		what = "Deployed"
	}
	m.st.AddAudit(save, store.Event{User: who, Server: r.Server, Event: j.Kind, Details: fmt.Sprintf("%s %q: %s", what, j.Name, res.Summary)})
}

// carryOut runs text on the run's server and collects its output.
func (m *Manager) carryOut(ctx context.Context, r *run, text string) (proto.RunState, error) {
	var last proto.RunState
	if err := m.ready(r.Server); err != nil {
		return last, err
	}
	id := fmt.Sprintf("%d-%d", r.ID, time.Now().UnixNano())
	if _, err := m.gw.FS(ctx, r.Server, proto.FSReq{Op: proto.FSRunStart, Unit: id, Script: text}); err != nil {
		return last, err
	}
	var next int64
	lost := time.Time{}
	asked := false
	for {
		if ctx.Err() != nil && !asked {
			asked = true
			if m.ctx.Err() != nil {
				return last, ctx.Err() // the hub is stopping; the script goes on
			}
			m.gw.FS(context.WithoutCancel(ctx), r.Server, proto.FSReq{Op: proto.FSRunStop, Unit: id})
		}
		b, err := m.gw.FS(context.WithoutCancel(ctx), r.Server, proto.FSReq{Op: proto.FSRunLook, Unit: id, Offset: next})
		var fe *agentgw.FSError
		switch {
		case err == nil:
			lost = time.Time{}
			if json.Unmarshal(b, &last) != nil {
				return last, errors.New("the server sent something that makes no sense")
			}
			next = last.Next
			r.mu.Lock()
			r.out += last.Output
			if over := len(r.out) - keepOutput; over > 0 {
				r.out = strings.ToValidUTF8(r.out[over:], "")
			}
			r.mu.Unlock()
			if last.Ended {
				return last, nil
			}
			if len(last.Output) > 100<<10 {
				continue // there is more
			}
		case errors.As(err, &fe):
			return last, errors.New("the server's agent was restarted during this")
		default: // the connection; the script goes on meanwhile
			if lost.IsZero() {
				lost = time.Now()
			} else if time.Since(lost) > 10*time.Minute {
				return last, errors.New("the connection to the server was lost")
			}
		}
		wait := time.Second
		if asked {
			wait = 300 * time.Millisecond
		}
		select {
		case <-time.After(wait):
		case <-m.ctx.Done():
		case <-stopWait(ctx, asked):
		}
	}
}

// stopWait ends a wait early when someone stops the run, but only the first time.
func stopWait(ctx context.Context, asked bool) <-chan struct{} {
	if asked {
		return nil
	}
	return ctx.Done()
}

// Stop ends a run.
func (m *Manager) Stop(id int64) bool {
	m.mu.Lock()
	r := m.runs[id]
	m.mu.Unlock()
	if r == nil {
		return false
	}
	r.mu.Lock()
	r.stopped = true
	r.mu.Unlock()
	r.cancel()
	return true
}

// StopJob ends all of a job's runs.
func (m *Manager) StopJob(job int64) {
	m.mu.Lock()
	var ids []int64
	for id, r := range m.runs {
		if r.JobID == job {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		m.Stop(id)
	}
}

// Output is what a run has printed so far, if it is running.
func (m *Manager) Output(id int64) (string, bool) {
	m.mu.Lock()
	r := m.runs[id]
	m.mu.Unlock()
	if r == nil {
		return "", false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return mask(r.out, r.env), true
}
