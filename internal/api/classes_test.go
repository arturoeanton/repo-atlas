package api_test

import (
	"net/url"
	"testing"
)

// TestClassDiagram: the «Clases» view of the demo, built on demand from the
// stored sources (no reanalysis), with evidence for every type and relation.
func TestClassDiagram(t *testing.T) {
	c := setup(t)
	if code, b := c.do("POST", "/api/auth/dev", ""); code != 200 {
		t.Fatalf("dev login: %d %s", code, b)
	}
	type member struct{ Name, Type, Vis string }
	type class struct {
		ID, Name, Kind, Repo, Package string
		Fields, Methods               []member
		Evidence                      struct {
			Path string
			Line int
		}
	}
	var v struct {
		Packages []struct {
			ID, Repo string
			Classes  int
		}
		Index     []struct{ ID, Name string }
		Package   string
		Classes   []class
		Ghosts    []class
		Relations []struct {
			From, To, Kind, Label string
			Evidence              struct {
				Path string
				Line int
			}
		}
	}
	pkg := "invoices-core:src/main/java/com/acme/invoices/service"
	c.json("/api/workspaces/acme/classes?package="+url.QueryEscape(pkg), &v)
	if v.Package != pkg || len(v.Packages) < 3 || len(v.Index) < 10 {
		t.Fatalf("vista: %s, %d paquetes, %d en el índice", v.Package, len(v.Packages), len(v.Index))
	}
	var svc *class
	for i := range v.Classes {
		if v.Classes[i].Name == "InvoiceService" {
			svc = &v.Classes[i]
		}
	}
	if svc == nil || svc.Evidence.Path == "" || svc.Evidence.Line == 0 || len(svc.Methods) == 0 {
		t.Fatalf("InvoiceService: %+v", svc)
	}
	found := false
	for _, r := range v.Relations {
		if r.From == svc.ID && r.Label == "repository" && r.Kind == "association" && r.Evidence.Line > 0 {
			found = true
		}
	}
	if !found {
		t.Errorf("InvoiceService → InvoiceRepository: %+v", v.Relations)
	}
	ghost := false
	for _, g := range v.Ghosts {
		if g.Name == "InvoiceRepository" && len(g.Fields) == 0 && len(g.Methods) == 0 {
			ghost = true
		}
	}
	if !ghost {
		t.Errorf("InvoiceRepository (otro paquete) va como fantasma: %+v", v.Ghosts)
	}
	// Focus on one class: it and its direct neighbours.
	var f struct {
		Focus   string
		Classes []class
	}
	c.json("/api/workspaces/acme/classes?focus="+url.QueryEscape(svc.ID), &f)
	if f.Focus != svc.ID || len(f.Classes) < 3 {
		t.Errorf("foco: %+v", f)
	}
}
