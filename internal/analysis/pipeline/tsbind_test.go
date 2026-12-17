package pipeline

import (
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/tsindex"
)

func TestBindTS(t *testing.T) {
	ix, err := tsindex.Parse([]byte(`{"version":1,"files":2,"calls":[
		{"path":"h.ts","line":5,"name":"keep","to":{"path":"orders.ts","line":1,"name":"save","body":true}},
		{"path":"h.ts","line":6,"name":"send","to":{"path":"ports.ts","line":1,"name":"send","owner":"Mailer","owner_kind":"interface"}},
		{"path":"h.ts","line":7,"name":"next","to":{"path":"h.ts","line":4,"name":"next"}},
		{"path":"h.ts","line":8,"name":"map","ext":true},
		{"path":"h.go","line":9,"name":"save","ext":true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	facts := model.Facts{
		Functions: []model.Function{
			{ID: "users.save", Name: "save", Path: "users.ts", Start: 1, End: 1},
			{ID: "orders.save", Name: "save", Path: "orders.ts", Start: 1, End: 3},
			{ID: "orders.inner", Name: "inner", Path: "orders.ts", Start: 2, End: 2},
		},
		Calls: []model.Call{
			{Path: "h.ts", Line: 5, Name: "keep"}, {Path: "h.ts", Line: 6, Name: "send"}, {Path: "h.ts", Line: 7, Name: "next"},
			{Path: "h.ts", Line: 8, Name: "map"}, {Path: "h.go", Line: 9, Name: "save"}, {Path: "h.ts", Line: 10, Name: "other"},
		},
	}
	bindTS(ix, &facts)
	c := facts.Calls
	if c[0].Target != "orders.save" || c[0].NotRepo {
		t.Errorf("keep: %+v", c[0])
	}
	if c[1].RecvType != "Mailer" || c[1].Target != "" || c[1].NotRepo {
		t.Errorf("send: %+v", c[1])
	}
	if !c[2].NotRepo || !c[3].NotRepo {
		t.Errorf("next, map: %+v %+v", c[2], c[3])
	}
	if c[4].NotRepo || c[5].NotRepo || c[5].Target != "" {
		t.Errorf("a Go call or an unbound one was touched: %+v %+v", c[4], c[5])
	}
}
