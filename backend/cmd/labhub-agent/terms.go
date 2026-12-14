package main

import (
	"errors"
	"log"
	"sync"
	"time"

	"labhub/internal/proto"
)

// Terminals that go on when nobody is watching: through a lost connection, a
// hub update or a closed browser. They end with their shell, when someone
// closes them, after half a day unwatched, or with the agent.
const (
	termKeep   = 12 * time.Hour
	termMost   = 30
	termReplay = 256 << 10 // output shown again to whoever comes back
)

type term struct {
	id, owner string
	tty       tty
	started   time.Time

	mu     sync.Mutex
	buf    []byte
	sink   func(proto.Msg) error // nil = nobody is watching
	sess   string
	unseen time.Time // since when nobody has been
}

type termSet struct {
	mu   sync.Mutex
	m    map[string]*term
	reap sync.Once
}

var terms = termSet{m: map[string]*term{}}

func (s *termSet) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}

func (s *termSet) list() []proto.Term {
	s.mu.Lock()
	all := make([]*term, 0, len(s.m))
	for _, t := range s.m {
		all = append(all, t)
	}
	s.mu.Unlock()
	out := []proto.Term{}
	for _, t := range all {
		t.mu.Lock()
		out = append(out, proto.Term{ID: t.id, Owner: t.owner, Started: t.started.Unix(), Watched: t.sink != nil, Program: t.tty.Foreground()})
		t.mu.Unlock()
	}
	return out
}

// get finds a terminal, or starts one under that id.
func (s *termSet) get(id, owner string, cols, rows uint16) (t *term, isNew bool, err error) {
	s.reap.Do(func() { go s.reaper() })
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.m[id]; t != nil {
		if t.owner != owner {
			return nil, false, errors.New("that terminal belongs to someone else")
		}
		return t, false, nil
	}
	if len(s.m) >= termMost {
		return nil, false, errors.New("too many terminals are open on this server: close some first")
	}
	f, err := startTTY(cols, rows)
	if err != nil {
		return nil, false, err
	}
	t = &term{id: id, owner: owner, tty: f, started: time.Now(), unseen: time.Now()}
	s.m[id] = t
	go t.run(s)
	return t, true, nil
}

func (t *term) run(s *termSet) {
	chunk := make([]byte, 32<<10)
	for {
		n, err := t.tty.Read(chunk)
		if n > 0 {
			t.mu.Lock()
			t.buf = append(t.buf, chunk[:n]...)
			if over := len(t.buf) - termReplay; over > 0 {
				t.buf = append([]byte(nil), t.buf[over:]...)
			}
			if t.sink != nil && t.sink(proto.Msg{Type: proto.TypeData, Session: t.sess, Data: append([]byte(nil), chunk[:n]...)}) != nil {
				t.sink, t.unseen = nil, time.Now()
			}
			t.mu.Unlock()
		}
		if err != nil {
			break
		}
	}
	t.tty.Wait()
	s.mu.Lock()
	delete(s.m, t.id)
	s.mu.Unlock()
	t.mu.Lock()
	if t.sink != nil {
		t.sink(proto.Msg{Type: proto.TypeClose, Session: t.sess})
	}
	t.mu.Unlock()
	t.tty.Close()
	log.Printf("terminal of %s ended", t.owner)
}

// watch shows the terminal to a session; whoever was watching stops.
func (t *term) watch(sess string, sink func(proto.Msg) error, cols, rows uint16, again bool) {
	t.mu.Lock()
	if t.sink != nil && t.sess != sess {
		t.sink(proto.Msg{Type: proto.TypeClose, Session: t.sess, Code: proto.CodeTaken})
	}
	t.sink, t.sess = sink, sess
	for b := t.buf; len(b) > 0; {
		n := min(len(b), 32<<10)
		if sink(proto.Msg{Type: proto.TypeData, Session: sess, Data: append([]byte(nil), b[:n]...)}) != nil {
			t.sink, t.unseen = nil, time.Now()
			break
		}
		b = b[n:]
	}
	t.mu.Unlock()
	if again { // a change of size makes full-screen programs draw themselves again
		t.tty.Resize(cols, rows+1)
		time.Sleep(60 * time.Millisecond)
	}
	t.tty.Resize(cols, rows)
}

// leave: that session has stopped watching.
func (t *term) leave(sess string) {
	t.mu.Lock()
	if t.sess == sess && t.sink != nil {
		t.sink, t.unseen = nil, time.Now()
	}
	t.mu.Unlock()
}

func (t *term) end() { t.tty.Kill() }

func (s *termSet) reaper() {
	for range time.Tick(time.Minute) {
		s.mu.Lock()
		for _, t := range s.m {
			t.mu.Lock()
			if t.sink == nil && time.Since(t.unseen) > termKeep {
				go t.end()
			}
			t.mu.Unlock()
		}
		s.mu.Unlock()
	}
}

func (a *agent) openTerm(m proto.Msg, cols, rows uint16) {
	t, isNew, err := terms.get(m.Term, m.Owner, cols, rows)
	if err != nil {
		a.send(proto.Msg{Type: proto.TypeClose, Session: m.Session, Error: err.Error()})
		return
	}
	a.mu.Lock()
	a.sessions[m.Session] = &session{tty: t.tty, term: t}
	a.mu.Unlock()
	go t.watch(m.Session, a.send, cols, rows, !isNew)
}
