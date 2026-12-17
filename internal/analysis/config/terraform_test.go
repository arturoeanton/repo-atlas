package config

import (
	"fmt"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func TestTerraformDeclaresInfrastructure(t *testing.T) {
	src := map[string][]byte{
		"terraform/main.tf": []byte(`# Memorystore
resource "google_redis_instance" "redis-cart" {
  name           = "redis-cart"
  memory_size_gb = 1
  region         = var.region
}

resource "aws_db_instance" "orders" {
  identifier = "orders-db"
  engine     = "postgres"
  tags = {
    name = "not-this"
  }
}

resource "google_sql_database_instance" "main" {
  database_version = "MYSQL_8_0"
  settings {
    tier = "db-f1-micro"
  }
}

resource "aws_sqs_queue" "events" {
  name = "${var.env}-events"
}

resource "null_resource" "x" {
  provisioner "local-exec" {
    command = "echo \"resource { }\""
  }
}

resource "aws_db_instance" "unknown" {
  engine = var.engine
}
`),
		"modules/storage/main.tf": []byte("resource \"aws_s3_bucket\" \"invoices\" {\n  bucket = \"acme-invoices\"\n}\n"),
		"app.env":                 []byte(""),
	}
	inv := model.Inventory{Terraform: []string{"terraform/main.tf", "modules/storage/main.tf"}}
	var got []string
	for _, i := range Parse("shop", inv, src).Infra {
		got = append(got, fmt.Sprintf("%s %s @%s:%d", i.Kind, i.Name, i.Evidence.Path, i.Evidence.Line))
	}
	want := []string{
		"s3 acme-invoices @modules/storage/main.tf:1",
		"redis redis-cart @terraform/main.tf:2",
		"postgres orders-db @terraform/main.tf:8",
		"mysql main @terraform/main.tf:16",
		"sqs events @terraform/main.tf:23", // an interpolated name says nothing: the label
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(Parse("shop", model.Inventory{}, src).Infra) != 0 {
		t.Error("infraestructura sin archivos de Terraform")
	}
}
