package main

import (
	"testing"

	"labhub/internal/proto"
)

func TestPaths(t *testing.T) {
	for in, want := range map[string]string{"/C:": `C:\`, "/c:/Users/a b": `C:\Users\a b`, "/D:/x/../y": `D:\y`} {
		if got, err := localPath(in); got != want || err != nil {
			t.Errorf("%s: %q %v", in, got, err)
		}
	}
	for _, in := range []string{"", "/", "C:/x", "/etc", `/C:/a\b`, "/C:/a:b", "/C:/con", "/C:/x/NUL", "/C:/a. ", "/C:/a.", "//server/share", "/C:/../../etc", "/CC:/x"} {
		if got, err := localPath(in); err == nil {
			t.Errorf("%s: allowed as %q", in, got)
		}
	}
	if wirePath(`C:\`) != "/C:" || wirePath(`C:\Users\x`) != "/C:/Users/x" {
		t.Error(wirePath(`C:\`))
	}
}

func TestWindowsLists(t *testing.T) {
	if l := listRoot(proto.FSReq{Op: proto.FSList, Path: "/"}); l == nil || len(l.Entries) == 0 {
		t.Error("no drives")
	}
	p, err := snapshot()
	if err != nil || len(p) == 0 || p[0].name == "" && p[1].name == "" {
		t.Errorf("%v %v", p, err)
	}
	s, err := listServices()
	if err != nil || len(s) == 0 {
		t.Errorf("%v %v", s, err)
	}
	var i proto.Info
	stats.sample(&i)
	if i.MemTotal == 0 || len(i.Detail.Disks) == 0 || len(i.Detail.Cores) == 0 {
		t.Errorf("%+v", i)
	}
}

func TestProtectedWindows(t *testing.T) {
	for _, n := range []string{"rpcss", "RpcSs", "labhub-agent", "Dnscache"} {
		if unitAllowed(n, "stop") == nil {
			t.Error(n)
		}
	}
	if unitAllowed("Spooler", "restart") != nil || unitAllowed("MSSQL$X", "stop") != nil || unitAllowed("Spooler", "delete") == nil {
		t.Error("names")
	}
}

func TestParseHealth(t *testing.T) {
	h := &proto.Health{Windows: &proto.Windows{}}
	parseHealth("junk\r\n{\"updates\":4,\"security\":2,\"failed\":0,\"antivirus\":\"X\",\"antivirus_on\":1,\"list_age\":0,\"disks\":[{\"device\":\"d\",\"model\":\"SSD\",\"ok\":true,\"temp\":30,\"worn\":1,\"hours\":5}],\"events\":[{\"time\":5,\"log\":\"System\",\"source\":\"s\",\"text\":\"t\",\"critical\":true}]}\r\n", h)
	if h.Updates != 4 || len(h.Smart) != 1 || len(h.Windows.Events) != 1 || h.Windows.AntivirusOn != 1 {
		t.Errorf("%+v %+v", h, h.Windows)
	}
}
