package states

import (
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func TestVerifyAndApplyAI(t *testing.T) {
	src := map[string]map[string][]byte{"svc": {
		"login.go": []byte("package x\n\nfunc Poll(p *P) {\n\tif p.State != \"pending\" {\n\t\treturn\n\t}\n\tif expired {\n\t\tp.State = \"failed\"\n\t}\n\tp.State = \"connected\"\n}\n"),
		"other.go": []byte("package x\n// p.State = \"hacked\"\n"),
	}}
	scope := AIScope{"svc/login.go": {1, 11}}
	prop := AIProposal{Machines: []AIMachine{{
		Entity: "Pending", Field: "State", Repo: "svc", Initial: "pending",
		Transitions: []AITransition{
			{From: "pending", To: "failed", Evidence: AIRef{Path: "login.go", Line: 8}, Guard: &AIRef{Path: "login.go", Line: 4}, Note: "expira"},
			{From: "*", To: "connected", Evidence: AIRef{Path: "login.go", Line: 10}},
			{From: "*", To: "invented", Evidence: AIRef{Path: "login.go", Line: 10}},                                                // line does not write it
			{From: "*", To: "hacked", Evidence: AIRef{Path: "other.go", Line: 2}},                                                   // not shown to the model
			{From: "draft", To: "connected", Evidence: AIRef{Path: "login.go", Line: 10}, Guard: &AIRef{Path: "login.go", Line: 4}}, // guard does not name «draft»
			{From: "pending", To: "connected", Evidence: AIRef{Path: "login.go", Line: 10}},                                         // guarded without guard
		},
	}}}
	p := VerifyAI(prop, src, scope, nil)
	if len(p.Machines) != 1 || len(p.Machines[0].Transitions) != 2 || p.Rejected != 4 {
		t.Fatalf("patch = %+v", p)
	}
	facts := model.Facts{Functions: []model.Function{{ID: "f", Name: "Poll", Path: "login.go", Start: 3, End: 11}}}
	ms := ApplyAI("svc", nil, &p, facts, "agy", "g")
	if len(ms) != 1 {
		t.Fatalf("machines = %+v", ms)
	}
	m := ms[0]
	if m.Source != "ia" || m.AI == nil || m.AI.Added != 2 || m.Name != "Pending.State" {
		t.Errorf("machine = %+v", m)
	}
	for _, tr := range m.Transitions {
		if !tr.AI || tr.Trigger != "Poll" || tr.Confidence != model.ConfLow {
			t.Errorf("transition = %+v", tr)
		}
	}
	for _, a := range m.Alerts {
		if a.Rule == "state-untested" {
			t.Error("an AI machine must not claim missing tests (the detector never looked)")
		}
	}

	// Transitions of a known SQL machine are added to it, not duplicated.
	known := []model.StateMachine{{ID: "svc:sm:sql:jobs.status", Name: "jobs.status", Entity: "jobs", Repo: "svc", Source: "sql",
		States: []model.State{{Name: "pending", Initial: true}, {Name: "done"}}, Transitions: []model.Transition{{From: "pending", To: "done", Evidence: model.Evidence{Path: "a.go", Line: 1}}}}}
	p2 := &AIPatch{Machines: []AIMachine{{Entity: "jobs", Field: "status", Repo: "svc", Transitions: []AITransition{{From: "*", To: "failed", Evidence: AIRef{Repo: "svc", Path: "login.go", Line: 8}}}}}}
	ms = ApplyAI("svc", known, p2, facts, "agy", "g")
	if len(ms) != 1 || len(ms[0].Transitions) != 2 || ms[0].AI == nil || ms[0].Source != "sql" {
		t.Fatalf("merge into known machine = %+v", ms)
	}
	if len(known[0].Transitions) != 1 {
		t.Error("ApplyAI must not modify the stored machines")
	}
}

func TestVerifyAIResolvesConstants(t *testing.T) {
	src := map[string]map[string][]byte{"svc": {"tenant.go": []byte("package r\n\nfunc (r *R) Create(t *Tenant) {\n\tif t.Status == \"\" {\n\t\tt.Status = core.TenantActive\n\t}\n}\n")}}
	consts := Consts{"svc": ConstsOf([]model.Const{{Name: "TenantActive", Value: "ACTIVE", Kind: "string"}, {Name: "local", Value: "x", Kind: "string", Func: "f"}})}
	prop := AIProposal{Machines: []AIMachine{{Entity: "tenants", Field: "status", Repo: "svc", Transitions: []AITransition{
		{From: "*", To: "ACTIVE", Evidence: AIRef{Path: "tenant.go", Line: 5}},
		{From: "*", To: "TenantActive", Evidence: AIRef{Path: "tenant.go", Line: 5}},      // same, named by the constant
		{From: "*", To: "core.TenantActive", Evidence: AIRef{Path: "tenant.go", Line: 5}}, // same, qualified
	}}}}
	p := VerifyAI(prop, src, AIScope{"svc/tenant.go": {1, 8}}, consts)
	if len(p.Machines) != 1 || len(p.Machines[0].Transitions) != 1 || p.Machines[0].Transitions[0].To != "ACTIVE" {
		t.Fatalf("patch = %+v", p)
	}
}
