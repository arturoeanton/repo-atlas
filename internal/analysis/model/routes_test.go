package model

import "testing"

func TestDisplayAndKeyRoutes(t *testing.T) {
	cases := []struct{ in, display, key string }{
		{"/scim/v2/{resource}", "/scim/v2/{resource}", "/scim/v2/{}"},
		{"/users/:id", "/users/{id}", "/users/{}"},
		{"/users/:id(\\d+)/", "/users/{id}", "/users/{}"},
		{"/items/<int:pk>/", "/items/{pk}", "/items/{}"},
		{"/items/<pk>", "/items/{pk}", "/items/{}"},
		{"/orders/{id:int}", "/orders/{id}", "/orders/{}"},
		{"/api/v{version:apiVersion}/x", "/api/v{version}/x", "/api/{}/x"},
		{"/files/{*path}", "/files/{path}", "/files/{}"},
		{"/v1/invoices/${invoice.id}/void", "/v1/invoices/{id}/void", "/v1/invoices/{}/void"},
		{"/a/${?}", "/a/{}", "/a/{}"},
		{"/a/{}", "/a/{}", "/a/{}"},
		{"/blog/[slug]", "/blog/{slug}", "/blog/{}"},
		{"/docs/[...parts]", "/docs/{parts}", "/docs/{}"},
		{"//x//y/?q=1", "/x/y", "/x/y"},
		{"", "/", "/"},
	}
	for _, c := range cases {
		if got := DisplayRoute(c.in); got != c.display {
			t.Errorf("DisplayRoute(%q) = %q, want %q", c.in, got, c.display)
		}
		if got := RouteKey(c.in); got != c.key {
			t.Errorf("RouteKey(%q) = %q, want %q", c.in, got, c.key)
		}
		if got := RouteKey(DisplayRoute(c.in)); got != c.key {
			t.Errorf("RouteKey(DisplayRoute(%q)) = %q, want %q", c.in, got, c.key)
		}
	}
}
