package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/boombuler/barcode"
	"github.com/boombuler/barcode/qr"

	"labhub/internal/agentgw"
	"labhub/internal/auth"
	"labhub/internal/phones"
	"labhub/internal/reach"
	"labhub/internal/store"
)

const apkName = "labhub.apk"

// pairings are the codes that new phones may use, each once.
type pairings struct {
	sync.Mutex
	m map[string]pairing // by the code's hash
}

type pairing struct {
	name, by string
	ends     time.Time
}

// SetRouter says who watches the router. Call before Handler.
func (api *API) SetRouter(r *phones.Router) { api.router = r }

// phoneHubs is where phones reach this hub, always encrypted, and the hash of who signed its certificate.
func (api *API) phoneHubs() (hubs []string, ca string) {
	block, _ := pem.Decode(api.ca)
	if api.securePort == "" || block == nil {
		return nil, ""
	}
	for _, p := range api.public() {
		if u, err := url.Parse(p); err == nil && u.Hostname() != "" && len(hubs) < 4 {
			if h := "https://" + net.JoinHostPort(u.Hostname(), api.securePort); !slices.Contains(hubs, h) {
				hubs = append(hubs, h)
			}
		}
	}
	sum := sha256.Sum256(block.Bytes)
	return hubs, hex.EncodeToString(sum[:])
}

// POST /api/v1/phones/pair (owner): a code to add a phone with.
func (api *API) pairPhone(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name string }
	if !readJSON(w, r, &in) {
		return
	}
	in.Name = strings.ToLower(strings.TrimSpace(in.Name))
	if !agentgw.ValidName(in.Name) {
		writeErr(w, http.StatusBadRequest, "name: letters, digits, dots, dashes and underscores, up to 63 characters")
		return
	}
	list, err := api.store.Phones(r.Context())
	if err != nil {
		serverErr(w, err)
		return
	}
	_, err = api.store.GetServer(r.Context(), in.Name)
	if err == nil || slices.ContainsFunc(list, func(p store.Phone) bool { return p.Name == in.Name }) {
		writeErr(w, http.StatusConflict, "that name is taken")
		return
	}
	hubs, ca := api.phoneHubs()
	if len(hubs) == 0 {
		writeErr(w, http.StatusConflict, "phones only connect encrypted, and this hub's HTTPS is off")
		return
	}
	if _, err := os.Stat(filepath.Join(api.agentDir, apkName)); err != nil {
		writeErr(w, http.StatusConflict, "this hub has no Android app: run make deploy on a computer with the Android SDK")
		return
	}
	code := auth.NewSecret("pt_")
	by := auth.UserFrom(r.Context()).Username
	p := &api.pairings
	p.Lock()
	if p.m == nil {
		p.m = map[string]pairing{}
	}
	for k, x := range p.m {
		if time.Now().After(x.ends) || x.name == in.Name {
			delete(p.m, k)
		}
	}
	p.m[auth.HashToken(code)] = pairing{in.Name, by, time.Now().Add(joinTokenTTL)}
	p.Unlock()
	// In the part after the #, which browsers keep to themselves.
	link := api.public()[0] + "/phone#" + url.Values{"h": {strings.Join(hubs, ",")}, "c": {ca}, "t": {code}}.Encode()
	var img bytes.Buffer
	q, err := qr.Encode(link, qr.M, qr.Unicode)
	if err == nil {
		q, err = barcode.Scale(q, q.Bounds().Dx()*5, q.Bounds().Dy()*5)
	}
	if err == nil {
		err = png.Encode(&img, q)
	}
	if err != nil {
		serverErr(w, err)
		return
	}
	api.audit(r, by, in.Name, "enroll", "Created a code to add a phone (valid 15 min)")
	writeJSON(w, http.StatusCreated, map[string]any{"name": in.Name, "link": link, "qr": "data:image/png;base64," + base64.StdEncoding.EncodeToString(img.Bytes()), "expires_at": rfc3339(time.Now().Add(joinTokenTTL).Unix())})
}

// POST /api/v1/phone/enroll (public, rate limited): a phone trades its code for a secret of its own.
func (api *API) enrollPhone(w http.ResponseWriter, r *http.Request) {
	ip := auth.ClientIP(r)
	if api.auth.Limited(ip) {
		writeErr(w, http.StatusTooManyRequests, "too many attempts, try again later")
		return
	}
	var in struct{ Token string }
	if !readJSON(w, r, &in) {
		return
	}
	k := auth.HashToken(strings.TrimSpace(in.Token))
	p := &api.pairings
	p.Lock()
	x, ok := p.m[k]
	delete(p.m, k)
	p.Unlock()
	if !ok || time.Now().After(x.ends) {
		api.auth.Failed(ip)
		writeErr(w, http.StatusUnauthorized, "this code is used or too old: make a new one in labhub")
		return
	}
	secret := auth.NewSecret("ps_")
	if err := api.store.AddPhone(r.Context(), x.name, auth.HashToken(secret), x.by); err != nil {
		serverErr(w, err)
		return
	}
	api.audit(r, x.by, x.name, "enroll", "Phone added from "+ip)
	writeJSON(w, http.StatusOK, map[string]string{"name": x.name, "secret": secret})
}

// POST /api/v1/phone/report (a phone, with its secret): how it is.
func (api *API) phoneReport(w http.ResponseWriter, r *http.Request) {
	secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ps_")
	if !ok {
		writeErr(w, http.StatusUnauthorized, "not a phone of this labhub")
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, "that report is too long")
		return
	}
	rep, err := phones.Parse(b)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "that isn't a report")
		return
	}
	clean, _ := json.Marshal(rep)
	if _, err := api.store.PhoneReport(r.Context(), auth.HashToken("ps_"+secret), auth.ClientIP(r), string(clean)); errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusUnauthorized, "not a phone of this labhub")
		return
	} else if err != nil {
		serverErr(w, err)
		return
	}
	hubs, _ := api.phoneHubs()
	writeJSON(w, http.StatusOK, map[string]any{"findings": phones.Findings(rep, time.Now()), "hubs": hubs})
}

// GET /api/v1/phones
func (api *API) listPhones(w http.ResponseWriter, r *http.Request) {
	list, err := api.store.Phones(r.Context())
	if err != nil {
		serverErr(w, err)
		return
	}
	out := []map[string]any{}
	for _, p := range list {
		rep, _ := phones.Parse([]byte(p.Report))
		findings := []phones.Finding{}
		if p.LastAt > 0 {
			findings = phones.Findings(rep, time.Now())
		}
		out = append(out, map[string]any{"id": p.ID, "name": p.Name, "added_at": rfc3339(p.AddedAt), "last_at": rfc3339(p.LastAt), "ip": p.IP, "sharing": api.phoneFiles.Sharing(p.ID), "report": rep, "findings": findings})
	}
	var router any
	if api.router != nil {
		router = api.router.State()
	}
	writeJSON(w, http.StatusOK, map[string]any{"phones": out, "router": router})
}

// DELETE /api/v1/phones/{id} (owner)
func (api *API) deletePhone(w http.ResponseWriter, r *http.Request) {
	p, ok := api.phone(w, r)
	if !ok {
		return
	}
	if err := api.store.DeletePhone(r.Context(), p.ID); err != nil {
		serverErr(w, err)
		return
	}
	api.phoneFiles.Stopped(p.ID)
	if api.phoneCache != nil {
		api.phoneCache.Forget(p.ID)
	}
	api.audit(r, auth.UserFrom(r.Context()).Username, p.Name, "enroll", "Removed phone; its secret no longer works")
	w.WriteHeader(http.StatusNoContent)
}

func (api *API) phone(w http.ResponseWriter, r *http.Request) (p store.Phone, ok bool) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	list, err := api.store.Phones(r.Context())
	if err != nil {
		serverErr(w, err)
		return p, false
	}
	i := slices.IndexFunc(list, func(p store.Phone) bool { return p.ID == id })
	if i < 0 {
		writeErr(w, http.StatusNotFound, "no such phone")
		return p, false
	}
	return list[i], true
}

// POST /api/v1/phones/{id}/ports (owner): what answers on it. Only ever on an
// address that the phone itself has just reported from.
func (api *API) phonePorts(w http.ResponseWriter, r *http.Request) {
	p, ok := api.phone(w, r)
	if !ok {
		return
	}
	if time.Since(time.Unix(p.LastAt, 0)) > 5*time.Minute {
		writeErr(w, http.StatusConflict, "open the labhub app on the phone first, so that labhub is sure where it is")
		return
	}
	ip, err := netip.ParseAddr(p.IP)
	ip = ip.Unmap()
	own := slices.ContainsFunc(reach.Local(), func(x net.IP) bool { return x.String() == ip.String() })
	if err != nil || !ip.Is4() || !ip.IsPrivate() || own || api.router != nil && api.router.State().IP == ip.String() {
		writeErr(w, http.StatusConflict, "the phone isn't on this computer's own network right now")
		return
	}
	api.audit(r, auth.UserFrom(r.Context()).Username, p.Name, "phone", "Checked the phone for open ports at "+ip.String())
	writeJSON(w, http.StatusOK, phones.Ports(r.Context(), ip.String()))
}

// GET /api/v1/phone/labhub.apk: the app. It holds no secrets.
func (api *API) downloadApp(w http.ResponseWriter, r *http.Request) {
	path := filepath.Join(api.agentDir, apkName)
	if _, err := os.Stat(path); err != nil {
		writeErr(w, http.StatusNotFound, "this hub has no Android app")
		return
	}
	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("Content-Disposition", `attachment; filename="labhub.apk"`)
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, path)
}
