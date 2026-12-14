// Package alerts notices when a server needs attention.
package alerts

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"labhub/internal/agentgw"
	"labhub/internal/lab"
	"labhub/internal/phones"
	"labhub/internal/proto"
	"labhub/internal/store"
	"labhub/internal/uptime"
)

const every = 15 * time.Second

// problem is something wrong now. It counts once it has lasted for after.
type problem struct {
	server, kind, text string
	after              time.Duration
	ease               bool // not bad enough to begin an alert, but enough to keep one going
}

func (p problem) key() string { return p.server + "\x00" + p.kind }

type Watcher struct {
	st      *store.Store
	gw      *agentgw.Gateway
	up      *uptime.Watcher
	router  *phones.Router
	lab     *lab.Lab
	notify  string // a URL that gets each alert as plain text, e.g. an ntfy topic; may be empty
	started time.Time
	since   map[string]time.Time // when each current problem was first seen
	open    map[string]int64     // alerts going on, by key
}

func New(st *store.Store, gw *agentgw.Gateway, up *uptime.Watcher, router *phones.Router, notify string) *Watcher {
	return &Watcher{st: st, gw: gw, up: up, router: router, notify: notify, started: time.Now(), since: map[string]time.Time{}, open: map[string]int64{}}
}

// SetLab also watches what is found on phones. Call before Run.
func (w *Watcher) SetLab(l *lab.Lab) { w.lab = l }

// Run watches until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	old, err := w.st.Alerts(ctx, true)
	if err != nil {
		log.Printf("alerts: %v", err)
	}
	for _, a := range old {
		w.open[problem{server: a.Server, kind: a.Kind}.key()] = a.ID
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			w.look(ctx, now)
		}
	}
}

func (w *Watcher) look(ctx context.Context, now time.Time) {
	servers, err := w.st.ListServers(ctx)
	if err != nil {
		return
	}
	jobs, err := w.st.ListSyncJobs(ctx)
	if err != nil {
		return
	}
	live := w.gw.Live()
	settled := now.Sub(w.started) > 2*time.Minute // agents need a moment after the hub starts
	var found []problem
	offline := map[string]bool{}
	for _, s := range servers {
		if st, ok := live[s.Name]; ok {
			found = append(found, check(s.Name, st.Info)...)
			continue
		}
		offline[s.Name] = true
		if s.LastSeenAt > 0 && settled {
			found = append(found, problem{server: s.Name, kind: "offline", text: s.Name + " went offline", after: 90 * time.Second})
		}
	}
	for _, j := range jobs {
		if j.Status == "failed" {
			found = append(found, problem{server: j.DstServer, kind: fmt.Sprintf("sync-%d", j.ID), text: fmt.Sprintf("Sync %q failed: %s", j.Name, j.Message)})
		}
	}

	for _, p := range w.up.Problems(ctx) {
		found = append(found, problem{kind: fmt.Sprintf("%s-%d", p.Kind, p.ID), text: p.Text})
	}
	list, err := w.st.Phones(ctx)
	if err != nil {
		return
	}
	for _, p := range list {
		rep, err := phones.Parse([]byte(p.Report))
		if err != nil || p.LastAt == 0 {
			continue
		}
		for _, f := range phones.Findings(rep, now) {
			if f.Level == "bad" {
				found = append(found, problem{server: p.Name, kind: "phone-" + f.Key, text: p.Name + ": " + f.Title})
			}
		}
	}
	if w.lab != nil {
		for _, t := range w.lab.Problems() {
			found = append(found, problem{kind: "lab " + t.Key, text: t.Title})
		}
	}
	if w.router != nil {
		if s := w.router.State(); s.Was != "" {
			found = append(found, problem{kind: "router", text: fmt.Sprintf("The router at %s suddenly has another hardware address (%s, was %s). It may have been replaced, or someone may be pretending to be it", s.IP, s.MAC, s.Was)})
		}
	}
	runs, err := w.st.LastRuns(ctx)
	if err != nil {
		return
	}
	todo, err := w.st.Jobs(ctx, "")
	if err != nil {
		return
	}
	for _, r := range runs {
		for _, j := range todo {
			// What a person started, they are looking at.
			if j.ID == r.JobID && r.By == "" && r.Status == "failed" {
				found = append(found, problem{kind: fmt.Sprintf("%s-%d@%s", j.Kind, j.ID, r.Server), text: fmt.Sprintf("%s on %s failed: %s", j.Name, r.Server, r.Summary)})
			}
		}
	}

	current := map[string]problem{}
	for _, p := range found {
		k := p.key()
		if _, going := w.open[k]; p.ease && !going {
			continue
		}
		current[k] = p
		if _, seen := w.since[k]; !seen {
			w.since[k] = now
		}
		if _, going := w.open[k]; !going && now.Sub(w.since[k]) >= p.after {
			id, err := w.st.AddAlert(ctx, p.server, p.kind, p.text)
			if err != nil {
				log.Printf("alerts: %v", err)
				continue
			}
			w.open[k] = id
			w.send(ctx, p.text)
		}
	}
	for k := range w.since {
		if _, still := current[k]; !still {
			delete(w.since, k)
		}
	}
	for k, id := range w.open {
		server, kind, _ := strings.Cut(k, "\x00")
		if _, still := current[k]; still || kind != "offline" && offline[server] || kind == "offline" && !settled || strings.HasPrefix(kind, "down-") && !w.known(kind) {
			continue // we can't know about the rest while it is off
		}
		if w.st.EndAlert(ctx, id) == nil {
			delete(w.open, k)
			if kind == "offline" {
				w.send(ctx, server+" is back online")
			} else if strings.HasPrefix(kind, "down-") {
				w.send(ctx, "Up again: "+w.name(kind))
			}
		}
	}
}

// name is what people call the check an alert was about.
func (w *Watcher) name(kind string) string {
	_, id, _ := strings.Cut(kind, "-")
	list, _ := w.st.Checks(context.Background())
	for _, c := range list {
		if strconv.FormatInt(c.ID, 10) == id {
			return c.Name
		}
	}
	return "a website"
}

// known: the check has been looked at since the hub started, or is gone.
func (w *Watcher) known(kind string) bool {
	id, _ := strconv.ParseInt(strings.TrimPrefix(kind, "down-"), 10, 64)
	list, err := w.st.Checks(context.Background())
	if err != nil {
		return false
	}
	for _, c := range list {
		if c.ID == id && !c.Paused {
			return w.up.Known(id)
		}
	}
	return true
}

func check(name string, info proto.Info) []problem {
	var out []problem
	// An alert begins at the first limit and ends below the second, so it doesn't flicker.
	level := func(kind, text string, value, begin, end float64, after time.Duration) {
		if value >= end {
			out = append(out, problem{name, kind, text, after, value < begin})
		}
	}
	level("cpu", name+": the CPU has been very busy for 5 minutes", info.CPU, 90, 80, 5*time.Minute)
	if info.MemTotal > 0 {
		level("memory", name+" is almost out of memory", 100*float64(info.MemUsed)/float64(info.MemTotal), 95, 90, 3*time.Minute)
	}
	if info.Uptime > 0 && info.Uptime < 15*60 {
		out = append(out, problem{name, "restart", name + " has just restarted", 0, false})
	}
	d := info.Detail
	if d == nil {
		return out
	}
	level("heat", fmt.Sprintf("%s is running hot: %.0f °C", name, d.Temp), d.Temp, 90, 85, 2*time.Minute)
	for _, k := range d.Disks {
		if k.Total > 0 {
			pct := 100 * float64(k.Used) / float64(k.Total)
			level("inodes "+k.Path, fmt.Sprintf("%s: disk %s has room for few more files", name, k.Path), k.Inodes, 92, 90, 0)
			level("disk "+k.Path, fmt.Sprintf("%s: disk %s is %.0f%% full", name, k.Path, pct), pct, 90, 88, 0)
		}
	}
	if h := d.Health; h != nil {
		if w := h.Windows; w != nil {
			if w.AntivirusOn == 0 {
				out = append(out, problem{name, "antivirus", name + ": virus protection is off", 5 * time.Minute, false})
			}
			if w.Firewall == 0 {
				out = append(out, problem{name, "firewall", name + ": the Windows firewall is off", 5 * time.Minute, false})
			}
		}
		if p := h.Power; p != nil && !p.Mains {
			out = append(out, problem{name, "power", fmt.Sprintf("%s is running on its battery: the power is out or unplugged", name), 45 * time.Second, false})
			if p.Battery >= 0 && p.Battery <= 20 {
				out = append(out, problem{name, "battery", fmt.Sprintf("%s: the battery is nearly empty (%d%%)", name, p.Battery), 0, false})
			}
		}
		for _, p := range h.ReadOnly {
			out = append(out, problem{name, "readonly " + p, fmt.Sprintf("%s can't write to disk %s any more: it may be failing", name, p), time.Minute, false})
		}
		for _, k := range h.Smart {
			if !k.OK {
				out = append(out, problem{name, "smart " + k.Device, fmt.Sprintf("%s: disk %s says it is failing. Copy what you need from it now", name, k.Device), 0, false})
			}
		}
		level("logins", fmt.Sprintf("%s: %d failed sign-ins in a day. Someone may be guessing passwords", name, h.FailedLogins), float64(h.FailedLogins), 50, 30, 0)
		for _, g := range h.GPUs {
			level("gpu "+g.Name, fmt.Sprintf("%s: the graphics card is very hot (%.0f °C)", name, g.Temp), g.Temp, 90, 85, 2*time.Minute)
		}
		level("pressure", name+" is short of memory: programs keep waiting for it", h.PressureMem, 40, 20, 2*time.Minute)
	}
	if s := d.Services; s != nil && s.FailedCount > 0 {
		out = append(out, problem{name, "services", fmt.Sprintf("%s: failed services: %s", name, strings.Join(s.Failed, ", ")), time.Minute, false})
	}
	return out
}

// send tells the outside, if that was set up.
func (w *Watcher) send(ctx context.Context, text string) {
	if w.notify == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.notify, bytes.NewReader([]byte(text)))
		if err != nil {
			log.Print("alerts: the notify address isn't valid")
			return
		}
		req.Header.Set("Content-Type", "text/plain; charset=utf-8")
		req.Header.Set("Title", "labhub")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			log.Print("alerts: could not send a notification")
			return
		}
		resp.Body.Close()
	}()
}
