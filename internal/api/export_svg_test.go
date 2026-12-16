package api_test

import (
	"regexp"
	"strconv"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/api"
)

// Edge labels in the exported topology (also used by the PDF report) never
// overlap each other or a node: before, "gRPC", "SQL · invoices" and topic
// names were printed on top of one another.
func TestTopologySVGLabelsDoNotOverlap(t *testing.T) {
	d := api.Diagram{Title: "t", Nodes: []api.DNode{{ID: "a", Label: "api-gateway"}, {ID: "b", Label: "invoices-core"}, {ID: "c", Label: "billing-service"}, {ID: "k", Label: "Kafka"}, {ID: "p", Label: "PostgreSQL"}}}
	for _, e := range [][2]string{{"a", "b"}, {"a", "c"}, {"b", "k"}, {"k", "c"}, {"c", "p"}, {"b", "p"}, {"a", "k"}} {
		d.Edges = append(d.Edges, api.DEdge{From: e[0], To: e[1], Label: "SQL · invoices, scores, payments"})
	}
	svg := api.SVG(d)
	re := regexp.MustCompile(`<text x="(\d+)" y="(\d+)" font-size="11" fill="#5B6472" text-anchor="middle" stroke`)
	type r struct{ x1, y1, x2, y2 int }
	var rs []r
	for _, m := range re.FindAllStringSubmatch(svg, -1) {
		x, _ := strconv.Atoi(m[1])
		y, _ := strconv.Atoi(m[2])
		hw := len([]rune("SQL · invoices, scores, payme…"))*62/10/2 + 4
		rs = append(rs, r{x - hw, y - 11, x + hw, y + 4})
	}
	if len(rs) == 0 {
		t.Fatal("ninguna etiqueta dibujada")
	}
	for i := range rs {
		for j := i + 1; j < len(rs); j++ {
			a, b := rs[i], rs[j]
			if a.x1 < b.x2 && b.x1 < a.x2 && a.y1 < b.y2 && b.y1 < a.y2 {
				t.Fatalf("etiquetas %d y %d se superponen: %+v %+v", i, j, a, b)
			}
		}
	}
}
