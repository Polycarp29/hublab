// Package phones judges what Android phones report about themselves, and
// watches over the network this hub is on.
package phones

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Report is what the app sends (android/src/ke/labhub/phone/Report.java). A nil pointer = the phone didn't say.
type Report struct {
	App          string    `json:"app"`
	Model        string    `json:"model"`
	Android      string    `json:"android"`
	SDK          int       `json:"sdk"`
	Patch        string    `json:"patch"` // 2026-11-05
	Battery      *int      `json:"battery"`
	Charging     bool      `json:"charging"`
	BatteryTemp  float64   `json:"battery_temp"`
	StorageTotal int64     `json:"storage_total"`
	StorageFree  int64     `json:"storage_free"`
	MemTotal     int64     `json:"mem_total"`
	MemFree      int64     `json:"mem_free"`
	Locked       *bool     `json:"locked"`
	Encrypted    *bool     `json:"encrypted"`
	ADB          bool      `json:"adb"`
	Developer    bool      `json:"developer"`
	UserCAs      []string  `json:"user_cas"`
	Network      string    `json:"network"` // wifi, mobile, other
	Wifi         string    `json:"wifi"`    // open, wep, owe, protected; "" = not known
	VPN          bool      `json:"vpn"`
	Proxy        string    `json:"proxy"`
	DNS          []string  `json:"dns"`
	PrivateDNS   *bool     `json:"private_dns"`
	Apps         int       `json:"apps"`
	Outside      int       `json:"outside"` // apps not from a shop
	Risky        []AppInfo `json:"risky"`
	FilesAllowed *bool     `json:"files_allowed"` // whether Android lets the app share files
	ShareError   string    `json:"share_error"`
	Unrestricted *bool     `json:"unrestricted"` // Android lets it run while the phone is locked
}

type AppInfo struct {
	Name string   `json:"name"`
	ID   string   `json:"id"`
	Shop bool     `json:"shop"`
	Can  []string `json:"can"` // screen, admin, notifications, sms
}

// Finding is something to know about a phone. Level is bad, warn or info.
type Finding struct {
	Key   string `json:"key"`
	Level string `json:"level"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

// Parse reads a report and cuts what is too long, as it comes from outside.
func Parse(b []byte) (Report, error) {
	var r Report
	if err := json.Unmarshal(b, &r); err != nil {
		return r, err
	}
	cut := func(s string, n int) string {
		s = strings.ToValidUTF8(strings.Map(func(c rune) rune {
			if c < ' ' {
				return -1
			}
			return c
		}, s), "")
		if rs := []rune(s); len(rs) > n {
			s = string(rs[:n])
		}
		return s
	}
	for _, p := range []*string{&r.App, &r.Model, &r.Android, &r.Patch, &r.Network, &r.Wifi, &r.Proxy, &r.ShareError} {
		*p = cut(*p, 80)
	}
	list := func(l []string, n int) []string {
		l = l[:min(len(l), n)]
		for i := range l {
			l[i] = cut(l[i], 160)
		}
		return l
	}
	r.UserCAs, r.DNS = list(r.UserCAs, 20), list(r.DNS, 8)
	r.Risky = r.Risky[:min(len(r.Risky), 60)]
	for i := range r.Risky {
		a := &r.Risky[i]
		a.Name, a.ID, a.Can = cut(a.Name, 60), cut(a.ID, 120), list(a.Can, 6)
	}
	return r, nil
}

var powers = map[string]string{"screen": "see and control the screen", "admin": "manage the phone", "notifications": "read notifications", "sms": "read text messages"}

// Findings lists what is wrong, worst first.
func Findings(r Report, now time.Time) []Finding {
	out := []Finding{}
	add := func(level, key, title, text string) { out = append(out, Finding{key, level, title, text}) }
	if len(r.UserCAs) > 0 {
		add("bad", "ca", "Encrypted traffic could be read", fmt.Sprintf("Someone added a certificate to this phone (%s). Whoever made it may be able to read what some apps send. Unless your IT team put it there, remove it under Settings, Security, Encryption and credentials, User credentials.", strings.Join(r.UserCAs[:min(3, len(r.UserCAs))], "; ")))
	}
	switch r.Wifi {
	case "open":
		add("bad", "wifi", "This Wi-Fi has no password", "Anyone nearby can watch what isn't encrypted. Use mobile data or a VPN instead.")
	case "wep":
		add("bad", "wifi", "This Wi-Fi's protection is broken", "It uses WEP, which can be cracked in minutes. Change the router to WPA2 or WPA3.")
	}
	if r.Proxy != "" {
		add("warn", "proxy", "Web traffic goes through another computer", fmt.Sprintf("This network's settings send it through %s. If you don't know that name, forget this Wi-Fi and join it again.", r.Proxy))
	}
	if r.Locked != nil && !*r.Locked {
		add("bad", "lock", "No screen lock", "Anyone who picks it up can use it. Set a PIN, pattern or fingerprint.")
	}
	if r.Encrypted != nil && !*r.Encrypted {
		add("bad", "encrypt", "Storage isn't encrypted", "Someone who takes the phone could read what is on it.")
	}
	for _, a := range r.Risky {
		if a.ID == "" {
			continue
		}
		can := []string{}
		for _, c := range a.Can {
			if p := powers[c]; p != "" {
				can = append(can, p)
			}
		}
		strong := slices.Contains(a.Can, "screen") || slices.Contains(a.Can, "admin")
		switch {
		case !a.Shop && strong:
			add("bad", "app-"+a.ID, fmt.Sprintf("%s could take over the phone", a.Name), fmt.Sprintf("It came from outside an app store and can %s. Spying apps look like this. Remove it unless you are sure of it. (%s)", strings.Join(can, ", "), a.ID))
		case !a.Shop && len(can) > 0:
			add("warn", "app-"+a.ID, fmt.Sprintf("%s can see private things", a.Name), fmt.Sprintf("It came from outside an app store and can %s. (%s)", strings.Join(can, ", "), a.ID))
		case a.Shop && strong:
			add("info", "app-"+a.ID, fmt.Sprintf("%s can %s", a.Name, strings.Join(can, ", ")), "It came from an app store. That is normal for screen readers and password managers.")
		}
	}
	if t, err := time.Parse("2006-01-02", r.Patch); err == nil {
		days := int(now.Sub(t).Hours() / 24)
		text := fmt.Sprintf("The last one is from %s. Look under Settings, System, System update.", t.Format("January 2006"))
		if days > 365 {
			add("bad", "patch", "No security updates for over a year", text+" If there are none, the maker has stopped supporting it.")
		} else if days > 120 {
			add("warn", "patch", "Security updates are behind", text)
		}
	}
	if r.ADB {
		add("warn", "adb", "USB debugging is on", "A computer it is plugged into could control it. Turn it off when you don't need it, under Settings, Developer options.")
	}
	if n := r.Outside; n > 0 {
		names := []string{}
		for _, a := range r.Risky {
			if !a.Shop && a.Name != "" && len(names) < 5 {
				names = append(names, a.Name)
			}
		}
		word := "apps"
		if n == 1 {
			word = "app"
		}
		add("info", "outside", fmt.Sprintf("%d %s from outside an app store", n, word), "Nobody has checked these for you: "+strings.Join(names, ", ")+".")
	}
	if r.StorageTotal > 0 && float64(r.StorageFree) < .05*float64(r.StorageTotal) {
		add("warn", "storage", "Storage is nearly full", "Updates may stop installing. Remove some files or apps.")
	}
	if r.BatteryTemp >= 45 {
		add("warn", "hot", "The battery is hot", fmt.Sprintf("It is at %.0f °C. Take it off the charger and out of the sun.", r.BatteryTemp))
	}
	rank := map[string]int{"bad": 0, "warn": 1, "info": 2}
	slices.SortStableFunc(out, func(a, b Finding) int { return rank[a.Level] - rank[b.Level] })
	return out
}
