package main

import (
	"log"
	"net/http"
	"os"

	"github.com/acme/api-gateway/internal/clients"
	"github.com/acme/api-gateway/internal/middleware"
	"github.com/acme/api-gateway/internal/routes"
	"github.com/go-chi/chi/v5"
)

func main() {
	invoices, err := clients.NewInvoices(os.Getenv("INVOICES_CORE_ADDR"))
	if err != nil {
		log.Fatal(err)
	}
	payments, err := clients.NewPayments(os.Getenv("BILLING_ADDR"))
	if err != nil {
		log.Fatal(err)
	}

	r := chi.NewRouter()
	r.Use(middleware.Auth)
	routes.Register(r, invoices, payments)

	log.Fatal(http.ListenAndServe(":8080", r))
}
