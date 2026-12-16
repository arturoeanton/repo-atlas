package main

import (
	"log"
	"os"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/acme/catalog/internal/api"
	"github.com/acme/catalog/internal/service"
	"github.com/acme/catalog/internal/store"
)

func main() {
	db, err := gorm.Open(postgres.Open(os.Getenv("DATABASE_DSN")), &gorm.Config{})
	if err != nil {
		log.Fatal(err)
	}

	users := store.NewUserRepository(db)
	products := store.NewProductRepository(db)
	categories := store.NewCategoryRepository(db)

	r := api.NewRouter(
		api.NewUserHandler(service.NewUserService(users)),
		api.NewProductHandler(service.NewProductService(products, categories)),
		api.NewCategoryHandler(categories),
	)
	if err := r.Run(":8080"); err != nil {
		log.Fatal(err)
	}
}
