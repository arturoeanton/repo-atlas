package routes

import (
	"io"
	"net/http"
	"os"
)

// RegisterAdmin monta las rutas de operación en el mux interno (puerto 9090).
// NOTE: este mux no pasa por middleware.Auth; solo debería ser accesible desde la red interna.
func RegisterAdmin(mux *http.ServeMux) {
	mux.HandleFunc("POST /admin/reindex", reindex)
}

func reindex(w http.ResponseWriter, r *http.Request) {
	target := os.Getenv("INVOICES_ADMIN_URL") + "/reindex?scope=" + r.URL.Query().Get("scope")
	resp, err := http.Post(target, "application/json", r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	body, _ := io.ReadAll(resp.Body)
	_, _ = w.Write(body)
}
