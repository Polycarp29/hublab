package uptime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"labhub/internal/store"
)

func TestTry(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("all is well")) })
	mux.HandleFunc("/bad", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) })
	mux.Handle("/move", http.RedirectHandler("/ok", http.StatusFound))
	plain, secure := httptest.NewServer(mux), httptest.NewTLSServer(mux)
	defer plain.Close()
	defer secure.Close()
	port := strings.TrimPrefix(plain.URL, "http://")
	for _, c := range []struct {
		c    store.Check
		want string // "" = fine
	}{
		{store.Check{Target: plain.URL + "/ok"}, ""},
		{store.Check{Target: plain.URL + "/move"}, ""},
		{store.Check{Target: plain.URL + "/ok", Keyword: "well"}, ""},
		{store.Check{Target: plain.URL + "/ok", Keyword: "ill"}, "doesn't say"},
		{store.Check{Target: plain.URL + "/bad"}, "error 503"},
		{store.Check{Target: secure.URL + "/ok"}, "isn't trusted"},
		{store.Check{Target: secure.URL + "/ok", Insecure: true}, ""},
		{store.Check{Target: port}, ""},
		{store.Check{Target: "127.0.0.1:1"}, "refuses"},
	} {
		_, err := Try(context.Background(), c.c)
		got := ""
		if err != nil {
			got = words(err)
		}
		if (got == "") != (c.want == "") || !strings.Contains(got, c.want) {
			t.Errorf("%+v: %q", c.c, got)
		}
	}
	for s, ok := range map[string]bool{"https://a.b/c": true, "a.b:22": true, "a.b": false, "ftp://a": false, "https://": false, "a b:1": false, ":80": false} {
		if (Valid(s) == nil) != ok {
			t.Errorf("%q", s)
		}
	}
}
