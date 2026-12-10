package syncjobs

import (
	"testing"
	"time"

	"labhub/internal/store"
)

func TestPermissions(t *testing.T) {
	for s, want := range map[string]uint32{"-rw-r--r--": 0o644, "-rwxr-x---": 0o750, "urwxr-xr-x": 0o755, "Lrw-------": 0o600, "": 0o600} {
		if got := permissions(s); got != want {
			t.Errorf("%q: got %o", s, got)
		}
	}
}

func TestDue(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	ago := func(min int64) int64 { return now.Unix() - min*60 }
	for _, c := range []struct {
		name string
		j    store.SyncJob
		want bool
	}{
		{"manual", store.SyncJob{StartedAt: 0}, false},
		{"never ran", store.SyncJob{EveryMinutes: 60}, true},
		{"too soon", store.SyncJob{EveryMinutes: 60, StartedAt: ago(59), Status: "ok"}, false},
		{"time", store.SyncJob{EveryMinutes: 60, StartedAt: ago(60), Status: "ok"}, true},
		{"cut short retries sooner", store.SyncJob{EveryMinutes: 60, StartedAt: ago(5), Status: "interrupted"}, true},
		{"but not at once", store.SyncJob{EveryMinutes: 60, StartedAt: ago(4), Status: "failed"}, false},
		{"partial waits its turn", store.SyncJob{EveryMinutes: 60, StartedAt: ago(30), Status: "partial"}, false},
	} {
		if got := due(&c.j, now); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}
