package phones

import (
	"strings"
	"testing"
	"time"
)

func keys(l []Finding) string {
	s := []string{}
	for _, f := range l {
		s = append(s, f.Level+":"+f.Key)
	}
	return strings.Join(s, " ")
}

func TestFindings(t *testing.T) {
	now := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	r, err := Parse([]byte(`{"patch":"2026-11-05","locked":true,"encrypted":true,"wifi":"protected","risky":[{"name":"TalkBack","id":"a","shop":true,"can":["screen"]}]}`))
	if err != nil || keys(Findings(r, now)) != "info:app-a" {
		t.Error(keys(Findings(r, now)), err)
	}
	r, _ = Parse([]byte(`{"patch":"2025-01-05","locked":false,"wifi":"open","proxy":"x","adb":true,"user_cas":["CN=x"],"outside":2,"storage_total":100,"storage_free":1,"risky":[{"name":"S\nP","id":"s","can":["screen","nonsense"]},{"name":"M","id":"m","can":["sms"]}]}`))
	if got := keys(Findings(r, now)); got != "bad:ca bad:wifi bad:lock bad:app-s bad:patch warn:proxy warn:app-m warn:adb warn:storage info:outside" {
		t.Error(got)
	}
	if r.Risky[0].Name != "SP" {
		t.Error("control characters stay")
	}
	if l := Findings(Report{}, now); len(l) != 0 {
		t.Error("it made something of nothing: ", keys(l))
	}
	if _, err := Parse([]byte("[]")); err == nil {
		t.Error("not a report")
	}
}

func TestRouter(t *testing.T) {
	at := time.Now()
	s := spot{"wlan0", "10.0.0.5", "10.0.0.1", "aa"}
	r := &Router{read: func() spot { return s }}
	step := func(d time.Duration) { at = at.Add(d); r.check(at) }
	step(0)
	step(10 * time.Second)
	if r.State().Was != "" {
		t.Error("nothing changed")
	}
	s.mac = "" // gone from the records for a moment
	step(10 * time.Second)
	s.mac = "bb"
	step(10 * time.Second)
	if x := r.State(); x.Was != "aa" || x.MAC != "bb" {
		t.Error(x)
	}
	s = spot{"wlan0", "10.0.0.9", "10.0.0.1", "cc"} // another network
	step(10 * time.Second)
	if r.State().Was != "" {
		t.Error("another network isn't a change")
	}
	s.mac = "dd" // the same one, after sleeping
	step(time.Hour)
	if r.State().Was != "" {
		t.Error("asleep")
	}
}
