package core

import (
	"context"
	"net/http"
	"time"
)

// updateRoutes: check for and install updates (see updater.go).
func (d *Daemon) updateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/update", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, d.upd.status())
	})
	mux.HandleFunc("POST /api/update/check", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		writeJSON(w, 200, d.upd.check(ctx))
	})
	mux.HandleFunc("POST /api/update/install", func(w http.ResponseWriter, r *http.Request) {
		st, err := d.upd.install()
		if err != nil {
			writeErr(w, 409, err.Error())
			return
		}
		writeJSON(w, 200, st)
	})
}
