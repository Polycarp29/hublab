package lab

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testLab(t *testing.T) *Lab {
	l := New(t.TempDir())
	os.MkdirAll(l.lists.dir, 0o700)
	for n, s := range map[string]string{
		"feodo.txt": "# c\n198.51.100.7\n10.0.0.1\n", "drop.json": `{"cidr":"203.0.113.0/24"}` + "\n" + `{"cidr":"0.0.0.0/0"}` + "\n" + `{"type":"metadata"}`,
		"stalkerware.yaml": "- name: Spy\n  names:\n  - x.y\n  packages:\n  - com.spy.app\n  websites:\n  - spy.example.net\n- name: Other\n  type: stalkerware\n  packages:\n  - com.other\n",
		"stalkerware.csv":  "SHA256,Package Name,Certificate,Version,App\n" + "aa5e52438f28275dc2a7e83b989e726f86ba53c915b44f126507763850197646,com.spy,AA,1,Spy\n",
	} {
		os.WriteFile(filepath.Join(l.lists.dir, n), []byte(s), 0o600)
	}
	l.lists.read()
	return l
}

func TestLists(t *testing.T) {
	l := testLab(t)
	if s := l.lists.state(); s.Nets != 2 || s.Apps != 2 || s.Hosts != 1 || s.Files != 2 || s.At == 0 {
		t.Errorf("%+v", s)
	}
	if l.lists.badHost("a.spy.example.net") != "Spy" || l.lists.badHost("example.net") != "" || l.lists.badPackage("com.other") != "Other" {
		t.Error("names")
	}
}

func TestTake(t *testing.T) {
	l := testLab(t)
	d := l.device("x")
	d.pkgs = map[int][]pkg{10001: {{id: "com.mine", uid: 10001, added: true}}, 1000: {{id: "android", uid: 1000}}, 10002: {{id: "com.idle", uid: 10002, added: true, from: "com.android.vending"}}}
	text := func(total, idle, app, rx string) string {
		return "@about\nM\n15\n2026-11-05\n@stat\ncpu  " + total + " 0 0 " + idle + " 0 0 0 0\n50 (a b) S 1 1 0 0 -1 0 0 0 0 0 " + app + " 0 0 0 20 0 1 0 77 0 9\n@ps\n PID UID USER RSS NAME\n50 10001 u0_a1 2048 com.mine:remote\n1 0 root 100 init\n2 0 root 0 [k]\n" +
			"@tcp\n sl local\n 0: 0100007F:1 0100007F:2 01 0:0 0:0 0 10001 0 1\n 1: 0100A8C0:1 076433C6:01BB 01 0:0 0:0 0 10001 0 1\n 2: 0000000000000000FFFF00000100A8C0:1 0000000000000000FFFF000008080808:0050 01 0:0 0:0 0 10001 0 1\n@net\n  mAppUidStatsMap:\n uid rxBytes rxPackets txBytes txPackets\n 10001 " + rx + " 1 50 1\n@mem\nMemTotal: 1000 kB\nMemAvailable: 400 kB\n@disk\n/dev/x 100 60 40 60% /data\n@battery\n  level: 77\n@front\n ResumedActivity: ActivityRecord{1 u0 com.mine/.Main t1}\n"
	}
	at := time.Now()
	l.take(d, text("100", "100", "10", "1000"), at)
	l.take(d, text("150", "150", "30", "3000"), at.Add(2*time.Second))
	v := d.live
	if v.CPU != 50 || v.Battery != 77 || v.Front != "com.mine" || v.MemFree != 400<<10 || len(v.Procs) != 2 || v.RxRate != 1000 {
		t.Errorf("%+v", v)
	}
	a := v.Apps[0]
	if len(v.Apps) != 2 || a.ID != "com.mine" || a.CPU != 20 || a.Rx != 3000 || a.Shop || !v.Apps[1].Shop || len(a.Conns) != 2 {
		t.Fatalf("%+v", v.Apps)
	}
	bad, http := 0, 0
	for _, c := range a.Conns {
		if c.Bad && c.To == "198.51.100.7" && c.Port == 443 {
			bad++
		}
		if c.To == "8.8.8.8" && c.Note == "not encrypted" {
			http++
		}
	}
	if bad != 1 || http != 1 || len(l.Problems()) != 1 {
		t.Errorf("%+v %+v", a.Conns, l.Problems())
	}
	l.Dismiss("x", "net:10001:198.51.100.7")
	l.take(d, text("200", "200", "30", "3000"), at.Add(4*time.Second))
	if len(l.Problems()) != 0 {
		t.Error("it came back")
	}
}

func TestPaths(t *testing.T) {
	for _, p := range []string{"/", "/data", "/sdcard/../data", "/sdcardx", "sdcard", "/sdcard/a\nb", ""} {
		if _, err := storage(p); err == nil {
			t.Error(p)
		}
	}
	if p, err := storage("/sdcard/a'b/../c"); p != "/sdcard/c" || err != nil {
		t.Error(p, err)
	}
	if quote("a'; rm x") != `'a'\''; rm x'` {
		t.Error(quote("a'; rm x"))
	}
	for a, ok := range map[string]bool{"192.168.1.2:5555": true, "8.8.8.8:5555": false, "host:1": false, "192.168.1.2": false, "-x:1": false} {
		if (nearby(a) == nil) != ok {
			t.Error(a)
		}
	}
}

func TestFilesJudged(t *testing.T) {
	l := testLab(t)
	d := l.device("x")
	l.judgeFile(d, "/sdcard//Download/photo.jpg.apk", "00")
	l.judgeFile(d, "/sdcard//a.com", eicar)
	l.judgeFile(d, "/sdcard//ok.jpg", "00")
	judgeKind(d, "/sdcard//p.jpg", "ELF shared object, 64-bit LSB arm64")
	judgeKind(d, "/sdcard//q.jpg", "JPEG image data")
	if len(l.Problems()) != 3 {
		t.Error(l.Problems())
	}
}

func TestAddresses(t *testing.T) {
	l := testLab(t)
	f := filepath.Join(t.TempDir(), "a.apk")
	h, _ := os.Create(f)
	z := zip.NewWriter(h)
	w, _ := z.Create("classes.dex")
	w.Write([]byte("\x00http://api.mine.co.ke/v1\x00https://x.spy.example.net/\x00http://schemas.android.com/apk\x00https://ok.com"))
	z.Close()
	h.Close()
	plain, bad, err := l.addresses(f)
	if err != nil || len(plain) != 1 || plain[0] != "api.mine.co.ke" || bad["x.spy.example.net"] != "Spy" {
		t.Error(plain, bad, err)
	}
	if _, _, err := l.addresses("/etc/hostname"); err == nil {
		t.Error("not an app")
	}
}
