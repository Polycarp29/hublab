package api

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"labhub/internal/auth"
	"labhub/internal/proto"
	"labhub/internal/store"
	"labhub/internal/wol"
)

const maxMACs = 8 // an agent's report is not trusted to be short

// wakeMACs picks the addresses to wake: the owner's setting if there is one,
// else the wired cards the agent last reported, else its wireless ones.
func wakeMACs(manual string, info proto.Info) []string {
	if manual != "" {
		return []string{manual}
	}
	wired, wireless := []string{}, []string{}
	for _, n := range info.NICs {
		mac, err := wol.Normalize(n.MAC)
		switch {
		case err != nil:
		case n.Wireless:
			wireless = append(wireless, mac)
		default:
			wired = append(wired, mac)
		}
	}
	out := wired
	if len(out) == 0 {
		out = wireless
	}
	return out[:min(len(out), maxMACs)]
}

// wake powers a server on with Wake-on-LAN.
func (api *API) wake(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	row, err := api.store.GetServer(r.Context(), name)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "no such server")
		return
	}
	if err != nil {
		serverErr(w, err)
		return
	}
	v := api.merge(*row, api.gw.Live())
	if v.Online {
		writeErr(w, http.StatusConflict, "server is already on")
		return
	}
	if len(v.WakeMACs) == 0 {
		writeErr(w, http.StatusConflict, "no MAC address is known for this server yet")
		return
	}
	user := auth.UserFrom(r.Context()).Username
	macs := strings.Join(v.WakeMACs, ", ")
	if err := wol.Send(v.WakeMACs, wol.Port); err != nil {
		log.Printf("wake %s: %v", name, err)
		api.audit(r, user, name, "power", "Power on failed: "+err.Error())
		writeErr(w, http.StatusBadGateway, "could not send the wake signal: "+err.Error())
		return
	}
	api.audit(r, user, name, "power", "Sent power-on signal to "+macs)
	writeJSON(w, http.StatusAccepted, map[string]any{"macs": v.WakeMACs})
}

// setMAC sets the address used to power a server on; "" goes back to automatic.
func (api *API) setMAC(w http.ResponseWriter, r *http.Request) {
	var in struct{ MAC string }
	if !readJSON(w, r, &in) {
		return
	}
	mac := strings.TrimSpace(in.MAC)
	if mac != "" {
		var err error
		if mac, err = wol.Normalize(mac); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	name := r.PathValue("name")
	err := api.store.SetServerMAC(r.Context(), name, mac)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "no such server")
		return
	}
	if err != nil {
		serverErr(w, err)
		return
	}
	msg := "Set MAC address to " + mac
	if mac == "" {
		msg = "Cleared MAC address"
	}
	api.audit(r, auth.UserFrom(r.Context()).Username, name, "power", msg)
	w.WriteHeader(http.StatusNoContent)
}
