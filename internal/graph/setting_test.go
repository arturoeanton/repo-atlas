package graph

import (
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// A call whose address is a setting of the program goes to the service that
// setting names; a variable of the code names nothing.
func TestExternalFromSetting(t *testing.T) {
	cases := []struct {
		o      model.Outbound
		id, lb string
		ok     bool
	}{
		{model.Outbound{BaseRef: "InventoryApi:BaseUrl"}, "ext:cfg:inventoryapi", "InventoryApi", true},
		{model.Outbound{BaseRef: "Services:Orders:Url"}, "ext:cfg:orders", "Orders", true},
		{model.Outbound{BaseRef: "baseUrl"}, "", "", false},
		{model.Outbound{BaseRef: "API_BASE"}, "", "", false},
		{model.Outbound{BaseRef: "_options.Value.BaseUrl"}, "", "", false},
		{model.Outbound{Host: "api.acme.io", BaseRef: "InventoryApi:BaseUrl"}, "ext:api.acme.io", "api.acme.io", true},
	}
	for _, c := range cases {
		id, lb, ok := External(c.o)
		if id != c.id || lb != c.lb || ok != c.ok {
			t.Errorf("%+v: %q %q %v", c.o, id, lb, ok)
		}
	}
}
