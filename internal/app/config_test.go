package app

import "testing"

func TestValidateSecretKey(t *testing.T) {
	strong := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cases := []struct {
		env, key string
		ok       bool
	}{
		{"development", "", true},
		{"production", "", false},
		{"production", "short", false},
		{"production", devSecret, false},
		{"production", "repoatlas-dev-secret-change-me", false},
		{"production", strong, true},
		{"staging", "", false},
	}
	for _, c := range cases {
		err := Config{Env: c.env, SecretKey: c.key, WebURL: "https://atlas.example"}.Validate()
		if (err == nil) != c.ok {
			t.Errorf("env=%s key=%q: err=%v", c.env, c.key, err)
		}
	}
}

func TestDevLoginOffOutsideDevelopment(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("DEV_LOGIN", "")
	t.Setenv("APP_SECRET_KEY", "")
	c := Load()
	if c.DevLogin {
		t.Fatal("DEV_LOGIN activo por defecto en producción")
	}
	if c.SecretKey != "" {
		t.Fatal("clave de desarrollo usada en producción")
	}
	if c.Validate() == nil {
		t.Fatal("producción sin APP_SECRET_KEY no falla")
	}
}

func TestValidateProductionLoginAndTLS(t *testing.T) {
	strong := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cases := []struct {
		web string
		dev bool
		ok  bool
	}{
		{"https://atlas.example", false, true},
		{"https://atlas.example", true, false}, // dev login = anyone is the token owner
		{"http://atlas.example", false, false}, // cookie in clear
		{"http://localhost:5173", false, true},
		{"http://127.0.0.1:8080", false, true},
		{"http://localhost.evil.example", false, false},
		{"", false, false},
	}
	for _, c := range cases {
		err := Config{Env: "production", SecretKey: strong, WebURL: c.web, DevLogin: c.dev}.Validate()
		if (err == nil) != c.ok {
			t.Errorf("web=%q dev=%v: err=%v", c.web, c.dev, err)
		}
	}
	// Development keeps working over http with the dev login.
	if err := (Config{Env: "development", WebURL: "http://10.0.0.5:5173", DevLogin: true}).Validate(); err != nil {
		t.Fatal(err)
	}
}
