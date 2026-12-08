package core

import (
	"encoding/json"
	"net/http"
)

// pairRoutes: connect, confirm, cancel and disconnect from the CLI and the apps.
func (d *Daemon) pairRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/pair", d.apiPair)
	mux.HandleFunc("POST /api/pair/{peer}/confirm", d.apiPairConfirm)
	mux.HandleFunc("POST /api/pair/{peer}/cancel", func(w http.ResponseWriter, r *http.Request) {
		d.CancelConnect(r.PathValue("peer"))
		writeJSON(w, http.StatusOK, map[string]string{"status": "cancelled"})
	})
	mux.HandleFunc("POST /api/pair/{peer}/forget", func(w http.ResponseWriter, r *http.Request) {
		d.Disconnect(r.PathValue("peer"))
		writeJSON(w, http.StatusOK, map[string]string{"status": "disconnected"})
	})
}

func (d *Daemon) apiPair(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Peer string `json:"peer"`
	}
	if json.NewDecoder(r.Body).Decode(&req) != nil || req.Peer == "" {
		writeErr(w, http.StatusBadRequest, "body must be {\"peer\": \"...\"}")
		return
	}
	pd, err := d.Connect(req.Peer)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, pd)
}

func (d *Daemon) apiPairConfirm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Always bool `json:"always"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	if err := d.ConfirmConnect(r.PathValue("peer"), req.Always); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "accepted"})
}
