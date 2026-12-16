package routes

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"time"

	"github.com/acme/shared-contracts/gen/go/invoicespb"
	"github.com/acme/shared-contracts/gen/go/paymentspb"
	"github.com/go-chi/chi/v5"
)

type Handler struct {
	invoices invoicespb.InvoiceServiceClient
	payments paymentspb.PaymentServiceClient
}

// Register monta las rutas públicas de la API.
func Register(r chi.Router, inv invoicespb.InvoiceServiceClient, pay paymentspb.PaymentServiceClient) {
	h := &Handler{invoices: inv, payments: pay}
	r.Post("/v1/invoices", h.CreateInvoice)
	r.Post("/v1/invoices/{id}/void", h.VoidInvoice)
	r.Post("/v1/payments", h.RegisterPayment)
	r.Get("/v1/portfolio", h.GetPortfolio)
	r.Get("/auth/callback", h.AuthCallback)
}

func (h *Handler) CreateInvoice(w http.ResponseWriter, r *http.Request) {
	var req invoicespb.CreateInvoiceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	if req.CustomerId == "" || len(req.Lines) == 0 {
		http.Error(w, "faltan datos", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	inv, err := h.invoices.CreateInvoice(ctx, &req)
	if err != nil {
		http.Error(w, "invoices-core no responde", http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(inv)
}

func (h *Handler) VoidInvoice(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	inv, err := h.invoices.VoidInvoice(r.Context(), &invoicespb.VoidInvoiceRequest{InvoiceId: id})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	_ = json.NewEncoder(w).Encode(inv)
}

func (h *Handler) RegisterPayment(w http.ResponseWriter, r *http.Request) {
	var req paymentspb.RegisterPaymentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "datos inválidos", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	p, err := h.payments.RegisterPayment(ctx, &req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	_ = json.NewEncoder(w).Encode(p)
}

func (h *Handler) GetPortfolio(w http.ResponseWriter, r *http.Request) {
	scoringURL := os.Getenv("ML_SCORING_URL")
	resp, err := http.Get(scoringURL + "/portfolio/" + r.URL.Query().Get("customer"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte("{}"))
}

func (h *Handler) AuthCallback(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	if code == "" {
		http.Error(w, "sin código", http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/", http.StatusFound)
}
