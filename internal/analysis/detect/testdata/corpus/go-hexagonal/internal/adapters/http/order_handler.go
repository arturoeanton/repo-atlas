package httpadapter

import (
	"encoding/json"
	"net/http"

	"github.com/acme/orders/internal/domain"
	"github.com/acme/orders/internal/usecases"
)

type OrderHandler struct {
	uc *usecases.OrderUseCase
}

func NewOrderHandler(uc *usecases.OrderUseCase) *OrderHandler {
	return &OrderHandler{uc: uc}
}

// Register uses Go 1.22 method+wildcard patterns.
func (h *OrderHandler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /orders/{id}", h.GetOrder)
	mux.HandleFunc("POST /orders", h.CreateOrder)
	mux.HandleFunc("POST /orders/{id}/pay", h.PayOrder)
	mux.HandleFunc("/version", versionHandler)
}

func (h *OrderHandler) GetOrder(w http.ResponseWriter, r *http.Request) {
	o, err := h.uc.GetOrder(r.Context(), r.PathValue("id"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, o)
}

func (h *OrderHandler) CreateOrder(w http.ResponseWriter, r *http.Request) {
	var in domain.Order
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	o, err := h.uc.PlaceOrder(r.Context(), in)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	writeJSON(w, http.StatusCreated, o)
}

func (h *OrderHandler) PayOrder(w http.ResponseWriter, r *http.Request) {
	o, err := h.uc.PayOrder(r.Context(), r.PathValue("id"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusPaymentRequired)
		return
	}
	writeJSON(w, http.StatusOK, o)
}

func versionHandler(w http.ResponseWriter, _ *http.Request) {
	_, _ = w.Write([]byte("1.3.0"))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
