package main

import (
	"database/sql"
	"log"
	"net/http"
	"os"

	_ "github.com/lib/pq"

	"github.com/acme/usersvc/internal/admin"
	"github.com/acme/usersvc/internal/httpapi"
	"github.com/acme/usersvc/internal/repository"
	"github.com/acme/usersvc/internal/service"
)

func main() {
	db, err := sql.Open("postgres", os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer db.Close()

	repo := repository.NewUserRepository(db)
	svc := service.NewUserService(repo)

	router := httpapi.NewRouter(httpapi.NewUserHandler(svc), admin.NewAdminHandler(svc))

	addr := ":8080"
	if v := os.Getenv("ADDR"); v != "" {
		addr = v
	}
	log.Printf("listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, router))
}
