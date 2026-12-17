package config

import (
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func find(t *testing.T, ss []model.DeclaredService, name string) model.DeclaredService {
	t.Helper()
	for _, s := range ss {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("service %q not declared in %+v", name, ss)
	return model.DeclaredService{}
}

// What the deployment files declare: names, the directory of each
// program's code, the addresses it is started with.
func TestServices(t *testing.T) {
	src := map[string][]byte{
		"compose.yaml": []byte(`services:
  checkout:
    build:
      context: ./
      dockerfile: ${CHECKOUT_DOCKERFILE}
    environment:
      - SHIPPING_ADDR
      - API_TOKEN=abc
    depends_on: [kafka]
  web:
    build: ./web
  kafka:
    image: ghcr.io/acme/kafka:3
`),
		"k8s/cart.yaml": []byte(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: cartservice
spec:
  template:
    metadata:
      labels:
        app: cart
    spec:
      containers:
        - name: server
          image: acme/cartservice:1.2
          env:
            - name: REDIS_ADDR
              value: "redis-cart:6379"
---
apiVersion: v1
kind: Service
metadata:
  name: cart
spec:
  selector:
    app: cart
`),
		"src/Host/AppHost.cs": []byte(`var builder = DistributedApplication.CreateBuilder(args);
var redis = builder.AddRedis("redis");
var postgres = builder.AddPostgres("postgres");
var catalogDb = postgres.AddDatabase("catalogdb");
var catalogApi = builder.AddProject<Projects.Catalog_API>("catalog-api").WithReference(catalogDb);
builder.AddDotnetProject("basket-api", "../Basket.API").WithReference(redis).WithReference(catalogApi);
`),
	}
	inv := model.Inventory{Compose: []string{"compose.yaml"}, K8s: []string{"k8s/cart.yaml"}, Manifests: []string{"src/Catalog.API/Catalog.API.csproj"}}
	env := map[string]string{"CHECKOUT_DOCKERFILE": "./src/checkout/Dockerfile", "SHIPPING_ADDR": "http://shipping:${SHIPPING_PORT}", "SHIPPING_PORT": "8080"}
	ss := Services("r", inv, src, env)

	c := find(t, ss, "checkout")
	if c.Dir != "src/checkout" || c.Env["SHIPPING_ADDR"] != "http://shipping:8080" || strings.Join(c.Refs, ",") != "kafka" {
		t.Errorf("checkout: %+v", c)
	}
	if _, ok := c.Env["API_TOKEN"]; ok {
		t.Error("a credential was kept")
	}
	if w := find(t, ss, "web"); w.Dir != "web" {
		t.Errorf("web: %+v", w)
	}
	if k := find(t, ss, "kafka"); k.Kind != "kafka" || k.Dir != "" {
		t.Errorf("kafka: %+v", k)
	}
	cart := find(t, ss, "cartservice")
	if strings.Join(cart.Aliases, ",") != "cart" || cart.Env["REDIS_ADDR"] != "redis-cart:6379" || cart.Source != "kubernetes" {
		t.Errorf("cartservice: %+v", cart)
	}
	if db := find(t, ss, "catalogdb"); db.Kind != "postgres" || db.Database != "catalogdb" {
		t.Errorf("catalogdb: %+v", db)
	}
	if api := find(t, ss, "catalog-api"); api.Dir != "src/Catalog.API" || strings.Join(api.Refs, ",") != "catalogdb" {
		t.Errorf("catalog-api: %+v", api)
	}
	if b := find(t, ss, "basket-api"); b.Dir != "src/Basket.API" || strings.Join(b.Refs, ",") != "catalog-api,redis" {
		t.Errorf("basket-api: %+v", b)
	}
}

func TestImageKind(t *testing.T) {
	for img, want := range map[string]string{
		"postgres:16": "postgres", "ghcr.io/x/valkey:8": "redis", "confluentinc/cp-kafka:7": "kafka", "acme/api:1": "",
		"prom/postgres-exporter": "", "redis/redisinsight": "", "mcr.microsoft.com/mssql/server": "sqlserver", "provectuslabs/kafka-ui": "",
	} {
		if got := ImageKind(img); got != want {
			t.Errorf("ImageKind(%q) = %q, want %q", img, got, want)
		}
	}
}

// A workload takes its environment from ConfigMaps declared in another
// file; an overlay that redeclares the map under the same name does not
// change what the workload beside the first one gets.
func TestConfigMapEnvironment(t *testing.T) {
	src := map[string][]byte{
		"k8s/config.yaml": []byte(`apiVersion: v1
kind: ConfigMap
metadata:
  name: service-api-config
data:
  ORDERS_API_ADDR: "orders:8080"
  DEMO_LOGIN_PASSWORD: "hunter2"
`),
		"k8s/frontend.yaml": []byte(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: frontend
spec:
  template:
    spec:
      containers:
        - name: front
          image: acme/frontend:1
          envFrom:
            - configMapRef:
                name: service-api-config
`),
		"overlays/monolith/config.yaml": []byte(`apiVersion: v1
kind: ConfigMap
metadata:
  name: service-api-config
data:
  ORDERS_API_ADDR: "monolith.internal:80"
`),
	}
	inv := model.Inventory{K8s: []string{"overlays/monolith/config.yaml", "k8s/frontend.yaml", "k8s/config.yaml"}}
	f := find(t, Services("r", inv, src, nil), "frontend")
	if f.Env["ORDERS_API_ADDR"] != "orders:8080" {
		t.Errorf("frontend env: %+v", f.Env)
	}
	if _, ok := f.Env["DEMO_LOGIN_PASSWORD"]; ok {
		t.Error("a credential of the ConfigMap was kept")
	}
}
