package config

import (
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// A chart's templates are read with the chart's values: the workload has
// its real name, image and addresses, and blocks a value turns off are
// not declared.
func TestHelmTemplatesWithChartValues(t *testing.T) {
	src := map[string][]byte{
		"helm-chart/Chart.yaml": []byte("apiVersion: v2\nname: shop\nappVersion: \"1.4.0\"\n"),
		"helm-chart/values.yaml": []byte(`images:
  repository: registry.example.com/shop
  tag: ""
cartService:
  create: true
  name: cartservice
cartDatabase:
  type: redis
  connectionString: "redis-cart:6379"
  inClusterRedis:
    create: true
    name: redis-cart
adService:
  create: false
  name: adservice
serviceAccounts:
  create: false
`),
		"helm-chart/templates/cartservice.yaml": []byte(`{{- if .Values.cartService.create }}
{{- if .Values.serviceAccounts.create }}
apiVersion: v1
kind: ServiceAccount
metadata:
  name: {{ .Values.cartService.name }}
---
{{- end }}
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ .Values.cartService.name }}
  namespace: {{ .Release.Namespace }}
  {{- with .Values.cartService.annotations }}
  annotations:
    {{- toYaml . | nindent 4 }}
  {{- end }}
spec:
  selector:
    matchLabels:
      app: {{ .Values.cartService.name }}
  template:
    metadata:
      labels:
        app: {{ .Values.cartService.name }}
    spec:
      {{- if .Values.serviceAccounts.create }}
      serviceAccountName: {{ .Values.cartService.name }}
      {{- else }}
      serviceAccountName: default
      {{- end }}
      containers:
        - name: server
          image: {{ .Values.images.repository }}/{{ .Values.cartService.name }}:{{ .Values.images.tag | default .Chart.AppVersion }}
          env:
            {{- if eq .Values.cartDatabase.type "redis" }}
            - name: REDIS_ADDR
              value: {{ .Values.cartDatabase.connectionString | quote }}
            {{- end }}
            {{- if eq .Values.cartDatabase.type "spanner" }}
            - name: SPANNER_CONNECTION_STRING
              value: {{ .Values.cartDatabase.connectionString | quote }}
            {{- end }}
---
apiVersion: v1
kind: Service
metadata:
  name: {{ .Values.cartService.name }}
spec:
  selector:
    app: {{ .Values.cartService.name }}
{{- end }}
`),
		"helm-chart/templates/adservice.yaml": []byte(`{{- if .Values.adService.create }}
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ .Values.adService.name }}
spec:
  template:
    spec:
      containers:
        - name: server
          image: ads
{{- end }}
`),
		"helm-chart/templates/redis.yaml": []byte(`{{- if .Values.cartDatabase.inClusterRedis.create }}
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ .Values.cartDatabase.inClusterRedis.name }}
spec:
  template:
    spec:
      containers:
        - name: redis
          image: redis:alpine
{{- end }}
`),
	}
	inv := model.Inventory{Helm: []string{"helm-chart/Chart.yaml", "helm-chart/templates/cartservice.yaml", "helm-chart/templates/adservice.yaml", "helm-chart/templates/redis.yaml"}}
	got := map[string]model.DeclaredService{}
	for _, s := range Services("shop", inv, src, nil) {
		got[s.Name] = s
	}
	cart, ok := got["cartservice"]
	if !ok {
		t.Fatalf("sin cartservice: %v", got)
	}
	if cart.Image != "registry.example.com/shop/cartservice:1.4.0" || cart.Env["REDIS_ADDR"] != "redis-cart:6379" {
		t.Errorf("cartservice: %+v", cart)
	}
	if _, ok := cart.Env["SPANNER_CONNECTION_STRING"]; ok {
		t.Errorf("rama apagada por los valores: %+v", cart.Env)
	}
	if r := got["redis-cart"]; r.Kind != "redis" {
		t.Errorf("redis: %+v", r)
	}
	if _, ok := got["adservice"]; ok {
		t.Error("un servicio con create: false está declarado")
	}
	for n := range got {
		if strings.Contains(n, "{{") {
			t.Errorf("nombre sin resolver: %q", n)
		}
	}
	cfg := Parse("shop", inv, src)
	if cfg.Env["REDIS_ADDR"] != "redis-cart:6379" {
		t.Errorf("env: %v", cfg.Env)
	}
	// A template without values stays as it was (nothing invented).
	delete(src, "helm-chart/values.yaml")
	for _, s := range Services("shop", inv, src, nil) {
		if s.Name == "cartservice" {
			t.Errorf("nombre inventado sin values.yaml: %+v", s)
		}
	}
}
