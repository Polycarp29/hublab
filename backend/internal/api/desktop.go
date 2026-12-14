package api

import (
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/gorilla/websocket"

	"labhub/internal/agentgw"
	"labhub/internal/auth"
	"labhub/internal/proto"
	"labhub/internal/store"
)

func (api *API) desktopAllowed(w http.ResponseWriter, r *http.Request) (*store.ServerRow, bool) {
	row, err := api.store.GetServer(r.Context(), r.PathValue("name"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "no such server")
		return nil, false
	}
	if err != nil {
		serverErr(w, err)
		return nil, false
	}
	if !row.HasCap("desktop") {
		writeErr(w, http.StatusForbidden, "remote desktop is turned off for this server")
		return nil, false
	}
	return row, true
}

// desktopOp asks the agent to do something, and answers the browser.
func (api *API) desktopOp(w http.ResponseWriter, r *http.Request, name string, req proto.FSReq) bool {
	err := api.gw.Supports(name, proto.FeatureDesktop)
	if err == nil {
		_, err = api.gw.FS(r.Context(), name, req)
	}
	var fe *agentgw.FSError
	switch {
	case err == nil:
		return true
	case errors.As(err, &fe):
		writeErr(w, fe.Code, fe.Msg)
	case errors.Is(err, agentgw.ErrOffline), errors.Is(err, agentgw.ErrNoFiles), errors.Is(err, agentgw.ErrNotWindows):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, agentgw.ErrTimeout):
		writeErr(w, http.StatusGatewayTimeout, err.Error())
	default:
		log.Printf("desktop on %s: %v", name, err)
		writeErr(w, http.StatusBadGateway, "the connection to the server was lost")
	}
	return false
}

// startDesktop makes sure it is running, so that problems (not installed...)
// are reported before the browser opens its WebSocket.
func (api *API) startDesktop(w http.ResponseWriter, r *http.Request) {
	row, ok := api.desktopAllowed(w, r)
	if ok && api.desktopOp(w, r, row.Name, proto.FSReq{Op: proto.FSDesktopStart, Keep: row.DesktopKeep}) {
		w.WriteHeader(http.StatusNoContent)
	}
}

func (api *API) stopDesktop(w http.ResponseWriter, r *http.Request) {
	row, ok := api.desktopAllowed(w, r)
	if ok && api.desktopOp(w, r, row.Name, proto.FSReq{Op: proto.FSDesktopStop}) {
		api.audit(r, auth.UserFrom(r.Context()).Username, row.Name, "desktop", "Shut down the remote desktop")
		w.WriteHeader(http.StatusNoContent)
	}
}

// keepDesktop sets whether it stays running when nobody is connected.
func (api *API) keepDesktop(w http.ResponseWriter, r *http.Request) {
	var in struct{ Keep bool }
	if !readJSON(w, r, &in) {
		return
	}
	row, ok := api.desktopAllowed(w, r)
	if !ok || !api.desktopOp(w, r, row.Name, proto.FSReq{Op: proto.FSDesktopKeep, Keep: in.Keep}) {
		return
	}
	if err := api.store.SetDesktopKeep(r.Context(), row.Name, in.Keep); err != nil {
		serverErr(w, err)
		return
	}
	msg := "Remote desktop now stops when nobody is connected"
	if in.Keep {
		msg = "Remote desktop now keeps running when nobody is connected"
	}
	api.audit(r, auth.UserFrom(r.Context()).Username, row.Name, "desktop", msg)
	w.WriteHeader(http.StatusNoContent)
}

// desktop is the WebSocket that carries the screen.
func (api *API) desktop(w http.ResponseWriter, r *http.Request) {
	row, ok := api.desktopAllowed(w, r)
	if !ok {
		return
	}
	if err := api.gw.Supports(row.Name, proto.FeatureDesktop); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	up := websocket.Upgrader{ReadBufferSize: 32 << 10, WriteBufferSize: 32 << 10, CheckOrigin: api.sameOrigin}
	conn, err := up.Upgrade(w, r, nil)
	if err != nil {
		return // Upgrade already wrote the error
	}
	defer conn.Close()

	user := auth.UserFrom(r.Context()).Username
	start := time.Now()
	api.audit(r, user, row.Name, "desktop", "Opened remote desktop")
	if err := api.gw.Desktop(row.Name, conn); err != nil {
		log.Printf("desktop %s@%s: %v", user, row.Name, err)
	}
	api.audit(r, user, row.Name, "desktop", "Closed remote desktop after "+time.Since(start).Round(time.Second).String())
}
