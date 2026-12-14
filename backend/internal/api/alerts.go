package api

import "net/http"

func (api *API) listAlerts(w http.ResponseWriter, r *http.Request) {
	list, err := api.store.Alerts(r.Context(), false)
	if err != nil {
		serverErr(w, err)
		return
	}
	type view struct {
		ID        int64  `json:"id"`
		Server    string `json:"server"`
		Kind      string `json:"kind"`
		Text      string `json:"text"`
		StartedAt string `json:"started_at"`
		EndedAt   string `json:"ended_at"` // "" = still so
	}
	out := make([]view, 0, len(list))
	for _, a := range list {
		out = append(out, view{a.ID, a.Server, a.Kind, a.Text, rfc3339(a.StartedAt), rfc3339(a.EndedAt)})
	}
	writeJSON(w, http.StatusOK, out)
}
