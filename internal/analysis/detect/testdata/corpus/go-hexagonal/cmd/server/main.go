package main

import (
	"database/sql"
	"log"
	"net/http"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib"

	httpadapter "github.com/acme/orders/internal/adapters/http"
	"github.com/acme/orders/internal/adapters/payment"
	"github.com/acme/orders/internal/adapters/postgres"
	"github.com/acme/orders/internal/usecases"
)

func main() {
	db, err := sql.Open("pgx", os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	repo := postgres.NewPostgresOrderRepository(db)
	gateway := payment.NewStripeGateway(os.Getenv("STRIPE_KEY"))
	uc := usecases.NewOrderUseCase(repo, gateway)

	mux := http.NewServeMux()
	httpadapter.NewOrderHandler(uc).Register(mux)

	log.Fatal(http.ListenAndServe(":8080", mux))
}
