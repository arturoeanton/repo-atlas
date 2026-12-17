package symbols

import (
	"fmt"
	"strings"
	"testing"
)

func TestEnvironmentTakenByDestructuring(t *testing.T) {
	src := `import express from 'express'

const {
  AD_ADDR = '',
  CART_ADDR: cartAddr = 'localhost:7070',
  PORT,
  ...rest
} = process.env
export const { VITE_API_URL } = import.meta.env;

function inner() {
  const { NOT_MODULE_LEVEL } = process.env
}
const { a, b } = somethingElse
`
	var got []string
	for _, c := range envPatternConsts("src/gateways/config.ts", []byte(src)) {
		got = append(got, fmt.Sprintf("%s=%s:%s@%d", c.Name, c.Kind, c.Value, c.Line))
	}
	want := "AD_ADDR=env:AD_ADDR@4 cartAddr=env:CART_ADDR@5 PORT=env:PORT@6 VITE_API_URL=env:VITE_API_URL@9"
	if strings.Join(got, " ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, " "), want)
	}
	if len(envPatternConsts("x.py", []byte(src))) != 0 {
		t.Error("solo en JS/TS")
	}
	facts, err := ExtractFile("typescript", "src/gateways/config.ts", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range facts.Consts {
		found = found || c.Name == "cartAddr" && c.Kind == "env" && c.Value == "CART_ADDR"
	}
	if !found {
		t.Errorf("la extracción no las trae: %+v", facts.Consts)
	}
}

func TestJavaEnvironmentMap(t *testing.T) {
	for expr, want := range map[string]string{
		`System.getenv().getOrDefault("AD_ADDR", "localhost")`: "AD_ADDR",
		`System.getenv().get("PORT")`:                          "PORT",
		`System.getenv("HOME")`:                                "HOME",
	} {
		if got := EnvKey(expr); got != want {
			t.Errorf("EnvKey(%s) = %q, want %q", expr, got, want)
		}
	}
}

func TestEnvDefault(t *testing.T) {
	for expr, want := range map[string]string{
		`os.getenv("ORDERS_URL", "http://orders:8080")`:         "http://orders:8080",
		`process.env.ORDERS_URL || 'http://orders:8080'`:        "http://orders:8080",
		`process.env.ORDERS_URL ?? "http://orders";`:            "http://orders",
		`os.environ.get("X") or "http://x"`:                     "http://x",
		`Environment.GetEnvironmentVariable("X") ?? "http://x"`: "http://x",
		`System.getenv().getOrDefault("AD_ADDR", "ads:9555")`:   "ads:9555",
		`os.getenv("X")`:                      "",
		"process.env.X || `http://${HOST}/x`": "",
		`os.getenv("X", other)`:               "",
	} {
		if got := envDefault(expr); got != want {
			t.Errorf("envDefault(%s) = %q, want %q", expr, got, want)
		}
	}
	cs := envPatternConsts("a.ts", []byte("const { AD_ADDR = 'ads:9555', PORT } = process.env\n"))
	if len(cs) != 2 || cs[0].Default != "ads:9555" || cs[1].Default != "" {
		t.Errorf("desestructuración: %+v", cs)
	}
}
