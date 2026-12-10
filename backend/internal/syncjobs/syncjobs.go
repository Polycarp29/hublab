// Package syncjobs copies new and changed files from a folder on one server
// to a folder on another, through the hub. It never deletes anything.
package syncjobs

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"path"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"labhub/internal/agentgw"
	"labhub/internal/proto"
	"labhub/internal/store"
)

var (
	ErrRunning = errors.New("this job is already running")
	errBroken  = errors.New("the server sent a file list that makes no sense")
)

const (
	maxFiles    = 300_000
	maxFailures = 100 // give up on a run after this many files fail
	atOnce      = 2   // jobs copying at the same time
	retryAfter  = 5   // minutes, after a run that was cut short
)

// Progress of a run. Bytes includes the file being copied now.
type Progress struct {
	Phase      string `json:"phase"` // waiting, comparing, copying
	Files      int64  `json:"files"`
	TotalFiles int64  `json:"total_files"`
	Bytes      int64  `json:"bytes"`
	TotalBytes int64  `json:"total_bytes"`
	Current    string `json:"current"`
}

type run struct {
	cancel  context.CancelFunc
	stopped bool // by a person
	p       Progress
}

type Manager struct {
	st   *store.Store
	gw   *agentgw.Gateway
	ctx  context.Context
	slot chan struct{}
	wg   sync.WaitGroup

	mu   sync.Mutex
	runs map[int64]*run
}

// New starts the scheduler; it stops, with all runs, when ctx ends.
func New(ctx context.Context, st *store.Store, gw *agentgw.Gateway) (*Manager, error) {
	m := &Manager{st: st, gw: gw, ctx: ctx, slot: make(chan struct{}, atOnce), runs: map[int64]*run{}}
	if err := st.InterruptSyncRuns(ctx); err != nil {
		return nil, err
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		t := time.NewTicker(20 * time.Second)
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

// Wait blocks until every run has recorded its result.
func (m *Manager) Wait() { m.wg.Wait() }

func (m *Manager) schedule(now time.Time) {
	jobs, err := m.st.ListSyncJobs(m.ctx)
	if err != nil {
		log.Printf("sync: %v", err)
		return
	}
	for _, j := range jobs {
		// A server that is off is not an error: the job stays due and runs
		// as soon as both are back, e.g. after a power cut.
		if due(j, now) && m.ready(j) == nil {
			if err := m.Start(j.ID, ""); err != nil && !errors.Is(err, ErrRunning) {
				log.Printf("sync %q: %v", j.Name, err)
			}
		}
	}
}

// offline reports which of a job's servers isn't connected, or nil.
func (m *Manager) offline(j *store.SyncJob) error {
	for _, name := range []string{j.SrcServer, j.DstServer} {
		if err := m.gw.Supports(name, proto.FeatureSync); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func due(j *store.SyncJob, now time.Time) bool {
	if j.EveryMinutes <= 0 {
		return false
	}
	wait := j.EveryMinutes
	if j.Status == "failed" || j.Status == "interrupted" {
		wait = min(wait, retryAfter)
	}
	return now.Unix() >= j.StartedAt+wait*60
}

// ready reports why a job can't run right now, or nil.
func (m *Manager) ready(j *store.SyncJob) error {
	for _, name := range []string{j.SrcServer, j.DstServer} {
		row, err := m.st.GetServer(m.ctx, name)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if !row.HasCap("sync") {
			return fmt.Errorf("sync is turned off for %s", name)
		}
		if err := m.gw.Supports(name, proto.FeatureSync); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

// Start begins a run. by is who asked; "" means the schedule.
func (m *Manager) Start(id int64, by string) error {
	j, err := m.st.SyncJob(m.ctx, id)
	if err != nil {
		return err
	}
	if err := m.ready(j); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(m.ctx)
	r := &run{cancel: cancel, p: Progress{Phase: "waiting"}}
	m.mu.Lock()
	if m.runs[id] != nil || m.ctx.Err() != nil {
		m.mu.Unlock()
		cancel()
		return ErrRunning
	}
	m.runs[id] = r
	m.wg.Add(1)
	m.mu.Unlock()
	go func() {
		defer m.wg.Done()
		defer cancel()
		m.perform(ctx, j, r, by)
		m.mu.Lock()
		delete(m.runs, id)
		m.mu.Unlock()
	}()
	return nil
}

// Stop ends a run, if there is one.
func (m *Manager) Stop(id int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.runs[id]; r != nil {
		r.stopped = true
		r.cancel()
	}
}

// Running returns the progress of every run, by job.
func (m *Manager) Running() map[int64]Progress {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[int64]Progress, len(m.runs))
	for id, r := range m.runs {
		out[id] = r.p
	}
	return out
}

func (m *Manager) update(r *run, f func(*Progress)) {
	m.mu.Lock()
	f(&r.p)
	m.mu.Unlock()
}

func (m *Manager) perform(ctx context.Context, j *store.SyncJob, r *run, by string) {
	save := context.WithoutCancel(ctx) // results are kept even when stopping
	select {
	case m.slot <- struct{}{}:
		defer func() { <-m.slot }()
	case <-ctx.Done():
		if err := m.st.FinishSyncRun(save, j.ID, "stopped", "Stopped before it began", 0, 0); err != nil {
			log.Printf("sync: %v", err)
		}
		return
	}
	if err := m.st.StartSyncRun(save, j.ID); err != nil {
		log.Printf("sync %q: %v", j.Name, err)
		return
	}
	res := m.copyAll(ctx, j, r)
	if res.err != nil {
		if off := m.offline(j); off != nil {
			res.err = off // says more than "unexpected EOF"
		}
	}

	if j.File != "" && res.err == nil && res.failed > 0 {
		res.err, res.example = errors.New(res.example), ""
	}

	m.mu.Lock()
	stopped := r.stopped
	m.mu.Unlock()
	status, msg := "ok", "Everything was already up to date"
	if res.files > 0 {
		msg = "Copied " + plural(res.files, "file")
	}
	if n := res.failed + res.skipped; n > 0 {
		status = "partial"
		msg += "; " + plural(n, "item") + " couldn't be copied"
		if res.example != "" {
			msg += " (" + res.example + ")"
		}
	}
	switch {
	case stopped:
		status, msg = "stopped", "Stopped after copying "+plural(res.files, "file")
	case m.ctx.Err() != nil:
		status, msg = "interrupted", "The hub stopped during this run"
	case res.err != nil:
		status, msg = "failed", res.err.Error()
		if res.files > 0 {
			msg += " (after copying " + plural(res.files, "file") + ")"
		}
	}
	if err := m.st.FinishSyncRun(save, j.ID, status, msg, res.files, res.bytes); err != nil {
		log.Printf("sync %q: %v", j.Name, err)
	}
	if j.Once && status == "ok" {
		if err := m.st.DeleteSyncJob(save, j.ID); err != nil {
			log.Printf("sync %q: %v", j.Name, err)
		}
	}
	// Scheduled runs that changed nothing would flood the audit log.
	if by != "" || res.files > 0 || status != j.Status {
		user := by
		if user == "" {
			user = "system"
		}
		m.st.AddAudit(save, store.Event{User: user, Server: j.DstServer, Event: "sync", Details: fmt.Sprintf("Sync %q from %s:%s to %s:%s: %s",
			j.Name, j.SrcServer, path.Join(j.SrcPath, j.File), j.DstServer, j.DstPath, msg)})
	}
}

type result struct {
	files, bytes    int64
	failed, skipped int64
	example         string
	err             error // the run as a whole failed
}

func (m *Manager) copyAll(ctx context.Context, j *store.SyncJob, r *run) (res result) {
	m.update(r, func(p *Progress) { p.Phase = "comparing" })
	src, skipped, err := m.files(ctx, j, j.SrcServer, j.SrcPath)
	if err != nil {
		res.err = fmt.Errorf("source folder: %w", err)
		return
	}
	if j.File != "" && len(src) == 0 {
		res.err = fmt.Errorf("%s is no longer there", path.Join(j.SrcPath, j.File))
		return
	}
	dst, _, err := m.files(ctx, j, j.DstServer, j.DstPath)
	if err != nil {
		res.err = fmt.Errorf("destination folder: %w", err)
		return
	}
	res.skipped = skipped
	if skipped > 0 {
		res.example = "some folders or names at the source can't be read"
	}

	// Same size and time: unchanged. Different size: changed. Otherwise compare contents.
	var todo []proto.TreeEntry
	for p, s := range src {
		d, there := dst[p]
		if there && d.Size == s.Size && d.MTime == s.MTime {
			continue
		}
		if there && d.Size == s.Size {
			same, err := m.sameContent(ctx, j, p)
			if fatal(err) || ctx.Err() != nil {
				res.err = err
				return
			}
			if err == nil && same {
				continue
			} // if we couldn't tell, copying it settles the matter
		}
		todo = append(todo, s)
	}
	sort.Slice(todo, func(a, b int) bool { return todo[a].Path < todo[b].Path })
	var total int64
	for _, e := range todo {
		total += e.Size
	}
	m.update(r, func(p *Progress) { p.Phase, p.TotalFiles, p.TotalBytes = "copying", int64(len(todo)), total })

	for _, e := range todo {
		if res.err = ctx.Err(); res.err != nil {
			return
		}
		before := res.bytes
		m.update(r, func(p *Progress) { p.Current, p.Bytes = e.Path, before })
		n, err := m.copyFile(ctx, j, e, func(n int64) { m.update(r, func(p *Progress) { p.Bytes = before + n }) })
		if err != nil {
			if fatal(err) || ctx.Err() != nil {
				res.err = err
				return
			}
			res.failed++
			if j.File != "" {
				res.example = err.Error()
			} else if res.example == "" {
				res.example = e.Path + ": " + err.Error()
			}
			if res.failed >= maxFailures {
				res.err = fmt.Errorf("too many files failed, for example %s", res.example)
				return
			}
			continue
		}
		res.files++
		res.bytes += n
		m.update(r, func(p *Progress) { p.Files = res.files })
	}
	return
}

// fatal errors would hit every remaining file too. A refusal from a server
// (*FSError) is about one file, unless its disk is full.
func fatal(err error) bool {
	if err == nil {
		return false
	}
	var fe *agentgw.FSError
	return !errors.As(err, &fe) || fe.Msg == proto.MsgDiskFull
}

// files lists what a job covers in one of its folders.
func (m *Manager) files(ctx context.Context, j *store.SyncJob, server, root string) (map[string]proto.TreeEntry, int64, error) {
	if j.File == "" {
		return m.tree(ctx, server, root)
	}
	// One file: don't make the server walk through everything below the folder.
	b, err := m.gw.FS(ctx, server, proto.FSReq{Op: proto.FSList, Path: root})
	if err != nil {
		return nil, 0, err
	}
	var l proto.FSListing
	if json.Unmarshal(b, &l) != nil {
		return nil, 0, errBroken
	}
	out := map[string]proto.TreeEntry{}
	for _, e := range l.Entries {
		if e.Name == j.File && e.Type == "file" {
			out[e.Name] = proto.TreeEntry{Path: e.Name, Size: e.Size, MTime: e.MTime, Mode: permissions(e.Mode)}
		}
	}
	if len(out) == 0 && l.Truncated {
		return nil, 0, errors.New("it holds too many files to find this one")
	}
	return out, 0, nil
}

// permissions reads the bits out of a listing's "-rw-r--r--".
func permissions(s string) uint32 {
	if len(s) < 9 {
		return 0o600
	}
	var bits uint32
	for _, c := range s[len(s)-9:] {
		bits <<= 1
		if c != '-' {
			bits |= 1
		}
	}
	return bits
}

func (m *Manager) tree(ctx context.Context, server, root string) (map[string]proto.TreeEntry, int64, error) {
	pr, pw := io.Pipe()
	out := map[string]proto.TreeEntry{}
	var skipped int64
	parsed := make(chan error, 1)
	go func() {
		err := func() error {
			sc := bufio.NewScanner(pr)
			sc.Buffer(make([]byte, 64<<10), 64<<10)
			for sc.Scan() {
				var e proto.TreeEntry
				if json.Unmarshal(sc.Bytes(), &e) != nil {
					return errBroken
				}
				if e.End {
					skipped = e.Skipped
					io.Copy(io.Discard, pr)
					return nil
				}
				// Agents are not trusted to stay inside the folder.
				if !filepath.IsLocal(e.Path) || path.Clean(e.Path) != e.Path || e.Size < 0 {
					return errBroken
				}
				if len(out) >= maxFiles {
					return fmt.Errorf("it has more than %d files", maxFiles)
				}
				out[e.Path] = e
			}
			if err := sc.Err(); err != nil {
				return err
			}
			return errBroken // no end marker: the list is incomplete
		}()
		pr.CloseWithError(err)
		parsed <- err
	}()
	err := m.gw.Fetch(ctx, server, proto.FSReq{Op: proto.FSTree, Path: root}, func(int64) io.Writer { return pw })
	pw.CloseWithError(err)
	perr := <-parsed
	if err == nil {
		err = perr
	}
	return out, skipped, err
}

func (m *Manager) sameContent(ctx context.Context, j *store.SyncJob, rel string) (bool, error) {
	var sums [2]string
	for i, at := range [][2]string{{j.SrcServer, j.SrcPath}, {j.DstServer, j.DstPath}} {
		b, err := m.gw.FSWait(ctx, at[0], proto.FSReq{Op: proto.FSHash, Path: at[1], To: rel}, 30*time.Minute)
		if err != nil {
			return false, err
		}
		if json.Unmarshal(b, &sums[i]) != nil || sums[i] == "" {
			return false, errBroken
		}
	}
	return sums[0] == sums[1], nil
}

// copyFile pipes one file from the source agent to the destination agent.
func (m *Manager) copyFile(ctx context.Context, j *store.SyncJob, e proto.TreeEntry, progress func(int64)) (int64, error) {
	n, err := m.pipeFile(ctx, j, e, progress)
	var fe *agentgw.FSError
	if err != nil && ctx.Err() == nil && !errors.As(err, &fe) && m.offline(j) == nil {
		// Both servers are fine, so it's this file: a bad disk sector, say.
		err = &agentgw.FSError{Msg: "the copy was interrupted"}
	}
	return n, err
}

func (m *Manager) pipeFile(ctx context.Context, j *store.SyncJob, e proto.TreeEntry, progress func(int64)) (int64, error) {
	pr, pw := io.Pipe()
	count := &counter{r: pr, report: progress}
	saved := make(chan error, 1)
	started := false
	err := m.gw.Fetch(ctx, j.SrcServer, proto.FSReq{Op: proto.FSSyncGet, Path: j.SrcPath, To: e.Path}, func(int64) io.Writer {
		started = true
		go func() {
			err := m.gw.Push(ctx, j.DstServer, proto.FSReq{Op: proto.FSSyncPut, Path: j.DstPath, To: e.Path, MTime: e.MTime, Mode: e.Mode}, -1, count)
			pr.CloseWithError(err) // stops the source if the destination gave up
			saved <- err
		}()
		return pw
	})
	if !started {
		return 0, err
	}
	pw.CloseWithError(err) // nil = complete; otherwise the destination discards its copy
	if serr := <-saved; serr != nil {
		return 0, serr
	}
	return count.n, err
}

type counter struct {
	r      io.Reader
	n      int64
	last   time.Time
	report func(int64)
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if now := time.Now(); now.Sub(c.last) > 200*time.Millisecond {
		c.last = now
		c.report(c.n)
	}
	return n, err
}

func plural(n int64, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}
