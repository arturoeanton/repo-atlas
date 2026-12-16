package states

import (
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func machineByName(ms []model.StateMachine, name string) *model.StateMachine {
	for i := range ms {
		if ms[i].Name == name {
			return &ms[i]
		}
	}
	return nil
}

func transitions(m *model.StateMachine) []string {
	var out []string
	for _, t := range m.Transitions {
		out = append(out, t.From+">"+t.To+"@"+t.Trigger)
	}
	return out
}

func TestSQLStateMachines(t *testing.T) {
	src := map[string][]byte{
		"migrations/001.sql": []byte(`CREATE TABLE payment_receipts (
    id UUID PRIMARY KEY,
    status VARCHAR(20) DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'APPROVED', 'REJECTED')),
    note TEXT
);
CREATE TABLE tenants (id UUID, status TEXT NOT NULL DEFAULT 'ACTIVE');
`),
		"repo/payment.go":      []byte("package repo\n\nfunc (r *R) Approve(id string) {\n\tr.db.Exec(`\n\t\tUPDATE payment_receipts SET status = 'APPROVED', reviewed_at = now()\n\t\tWHERE id = $1 AND status = 'PENDING'`, id)\n}\n\nfunc (r *R) Reject(id string) {\n\tr.db.Exec(`UPDATE payment_receipts SET status = 'REJECTED' WHERE id = $1 AND status IN ('PENDING')`, id)\n}\n\nfunc (r *R) Set(id, s string) {\n\tr.db.Exec(`UPDATE payment_receipts SET status = $2 WHERE id = $1`, id, s)\n}\n"),
		"repo/tenant.go":       []byte("package repo\n\nfunc (r *R) Churn() {\n\tr.db.Exec(`\n\t\tUPDATE tenants t\n\t\tSET status = 'CHURNED'\n\t\tFROM subscriptions s\n\t\tWHERE s.tenant_id = t.id AND t.status = 'ACTIVE' AND s.status = 'TRIAL'`)\n}\n\nfunc (r *R) Delete(id string) {\n\tr.db.Exec(`UPDATE tenants SET status='deleted' WHERE id=$1 AND status<>'deleted'`, id)\n}\n"),
		"repo/payment_test.go": []byte("package repo\n// expects 'APPROVED'\n"),
	}
	facts := model.Facts{Functions: []model.Function{
		{ID: "a", Name: "Approve", Path: "repo/payment.go", Start: 3, End: 7},
		{ID: "b", Name: "Reject", Path: "repo/payment.go", Start: 9, End: 11},
		{ID: "c", Name: "Set", Path: "repo/payment.go", Start: 13, End: 15},
		{ID: "d", Name: "Churn", Path: "repo/tenant.go", Start: 3, End: 9},
		{ID: "e", Name: "Delete", Path: "repo/tenant.go", Start: 11, End: 13},
	}}
	ms := SQL("svc", facts, src)

	pr := machineByName(ms, "payment_receipts.status")
	if pr == nil {
		t.Fatalf("payment_receipts.status not detected: %+v", ms)
	}
	if got := strings.Join(transitions(pr), " "); got != "PENDING>APPROVED@Approve PENDING>REJECTED@Reject" {
		t.Errorf("transitions = %s", got)
	}
	if pr.Source != "sql" || pr.Entity != "payment_receipts" || pr.Evidence.Path != "migrations/001.sql" || pr.Evidence.Line != 3 {
		t.Errorf("machine header = %+v", pr)
	}
	if len(pr.Dynamic) != 1 || pr.Dynamic[0].Line != 14 {
		t.Errorf("SET status = $2 must be recorded as dynamic: %+v", pr.Dynamic)
	}
	states := map[string]model.State{}
	for _, s := range pr.States {
		states[s.Name] = s
	}
	if !states["PENDING"].Initial || !states["APPROVED"].Final || !states["REJECTED"].Final || !states["APPROVED"].Tested || states["REJECTED"].Tested {
		t.Errorf("states = %+v", pr.States)
	}
	if pr.Transitions[0].Evidence.Line != 5 || !pr.Transitions[0].Guarded || pr.Transitions[0].Confidence != model.ConfHigh {
		t.Errorf("first transition = %+v", pr.Transitions[0])
	}

	tn := machineByName(ms, "tenants.status")
	if tn == nil {
		t.Fatal("tenants.status not detected")
	}
	// s.status = 'TRIAL' belongs to subscriptions (alias s), not to tenants;
	// «<> 'deleted'» is a guard but says nothing about the origin.
	if got := strings.Join(transitions(tn), " "); got != "ACTIVE>CHURNED@Churn *>deleted@Delete" {
		t.Errorf("tenants transitions = %s", got)
	}
	for _, s := range tn.States {
		if s.Name == "TRIAL" {
			t.Error("TRIAL is a state of subscriptions, not of tenants")
		}
	}
}

func TestEnumUnguardedTransitionComesFromAnyState(t *testing.T) {
	src := map[string][]byte{"o.go": []byte("package o\n\ntype OrderStatus string\n\nconst (\n\tPending OrderStatus = \"pending\"\n\tPaid OrderStatus = \"paid\"\n)\n\nfunc Pay(o *O) {\n\to.Status = Paid\n}\n")}
	facts := model.Facts{
		Enums:     []model.Enum{{Name: "OrderStatus", Path: "o.go", Line: 3, Members: []string{"Pending", "Paid"}}},
		Functions: []model.Function{{ID: "p", Name: "Pay", Path: "o.go", Start: 10, End: 12}},
	}
	ms := Run("svc", facts, src)
	if len(ms) != 1 || len(ms[0].Transitions) != 1 {
		t.Fatalf("machines = %+v", ms)
	}
	if tr := ms[0].Transitions[0]; tr.From != AnyState || tr.To != "Paid" || tr.Guarded {
		t.Errorf("an assignment without a comparison must not be attributed to the initial state: %+v", tr)
	}
}
