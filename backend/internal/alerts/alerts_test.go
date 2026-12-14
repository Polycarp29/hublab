package alerts

import (
	"context"
	"testing"
	"time"

	"labhub/internal/agentgw"
	"labhub/internal/proto"
	"labhub/internal/store"
	"labhub/internal/uptime"
)

func TestCheck(t *testing.T) {
	info := proto.Info{CPU: 85, MemUsed: 96, MemTotal: 100, Detail: &proto.Detail{Disks: []proto.Disk{{Path: "/", Used: 89, Total: 100}, {Path: "/srv", Used: 98, Total: 100}}}}
	begin := map[string]bool{}
	for _, p := range check("a", info) {
		begin[p.kind] = !p.ease
	}
	for kind, want := range map[string]bool{"cpu": false, "memory": true, "disk /": false, "disk /srv": true} {
		if got, ok := begin[kind]; !ok || got != want {
			t.Errorf("%s: %v %v", kind, got, ok)
		}
	}
}

func TestOffline(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.UpsertServer(ctx, "box", "{}"); err != nil {
		t.Fatal(err)
	}
	gw := agentgw.New("", st, func() []string { return nil }, "")
	w := New(st, gw, uptime.New(st), nil, "")
	count := func(open bool) int { l, _ := st.Alerts(ctx, open); return len(l) }
	now := w.started
	w.look(ctx, now.Add(time.Minute))
	w.look(ctx, now.Add(3*time.Minute))
	if count(true) != 0 {
		t.Fatal("too soon")
	}
	w.look(ctx, now.Add(5*time.Minute))
	w.look(ctx, now.Add(6*time.Minute))
	if count(true) != 1 {
		t.Fatalf("got %d alerts", count(true))
	}
	// a hub that restarts doesn't raise it again, nor end it at once
	w2 := New(st, gw, uptime.New(st), nil, "")
	for _, a := range func() []store.Alert { l, _ := st.Alerts(ctx, true); return l }() {
		w2.open[problem{server: a.Server, kind: a.Kind}.key()] = a.ID
	}
	w2.look(ctx, w2.started.Add(time.Second))
	w2.look(ctx, w2.started.Add(10*time.Minute))
	if count(false) != 1 || count(true) != 1 {
		t.Fatal("restarted badly")
	}
	st.DeleteServer(ctx, "box")
	w2.look(ctx, w2.started.Add(11*time.Minute))
	if count(true) != 0 {
		t.Fatal("a removed server keeps its alert")
	}
}
