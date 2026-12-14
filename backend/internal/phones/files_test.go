package phones

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"labhub/internal/lab"
)

func TestFilesOfPhones(t *testing.T) {
	f, ctx := NewFiles(), context.Background()
	if _, err := f.List(ctx, 1, "/sdcard"); !errors.Is(err, ErrNotShared) {
		t.Fatal(err)
	}
	saved := ""
	go func() {
		for {
			j := f.Wait(ctx, 1, time.Second)
			if j == nil {
				continue
			}
			switch j.Op {
			case "list":
				f.Done(1, j.ID, Reply{Files: []lab.File{{Name: "a"}, {Name: "../b"}}})
			case "get":
				if f.Take(2, j.ID, strings.NewReader("x"), 1) == nil || f.Done(2, j.ID, Reply{}) {
					t.Error("another phone may touch it")
				}
				if strings.HasSuffix(j.Path, "short") {
					f.Take(1, j.ID, strings.NewReader("he"), 5)
					continue
				}
				f.Take(1, j.ID, strings.NewReader("hello"), 5)
				f.Done(1, j.ID, Reply{})
			case "put":
				w := httptest.NewRecorder()
				f.Give(1, j.ID, w)
				saved = w.Body.String()
				f.Done(1, j.ID, Reply{Error: "there", Code: 409})
			}
		}
	}()
	time.Sleep(50 * time.Millisecond)
	if l, err := f.List(ctx, 1, "/sdcard"); err != nil || len(l) != 1 {
		t.Error(l, err)
	}
	var b bytes.Buffer
	if err := f.Get(ctx, 1, "/sdcard/x", &b); err != nil || b.String() != "hello" {
		t.Error(b.String(), err)
	}
	if err := f.Get(ctx, 1, "/sdcard/short", &b); err == nil {
		t.Error("half a file passed for whole")
	}
	if err := f.Put(ctx, 1, "/sdcard/x", strings.NewReader("new"), 3, false); !errors.Is(err, lab.ErrExists) || saved != "new" {
		t.Error(err, saved)
	}
	if _, err := f.List(ctx, 1, "/sdcard/../data"); !errors.Is(err, lab.ErrPath) {
		t.Error(err)
	}
	if _, err := f.List(ctx, 2, "/sdcard"); !errors.Is(err, ErrNotShared) {
		t.Error("another phone", err)
	}
}
