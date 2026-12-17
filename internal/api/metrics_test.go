package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

type metricsView struct {
	Code struct {
		Repos []struct {
			Repo           string   `json:"repo"`
			AvgComplexity  *float64 `json:"avg_complexity"`
			Coverage       *float64 `json:"coverage"`
			CoverageSource string   `json:"coverage_source"`
			Flags          []string `json:"flags"`
		} `json:"repos"`
		Hotspots    []any `json:"hotspots"`
		HotspotDays int   `json:"hotspot_days"`
	} `json:"code"`
	Delivery struct {
		DORA []struct {
			Key   string   `json:"key"`
			Value *float64 `json:"value"`
			State string   `json:"state"`
			Needs string   `json:"needs"`
			Why   string   `json:"why"`
		} `json:"dora"`
		PRs struct {
			State   string `json:"state"`
			Samples int    `json:"samples"`
		} `json:"prs"`
	} `json:"delivery"`
	Sources []struct {
		Key, State, Detail string
	} `json:"sources"`
	CanUpload bool `json:"can_upload"`
}

func (v metricsView) source(k string) string {
	for _, s := range v.Sources {
		if s.Key == k {
			return s.State
		}
	}
	return ""
}

// TestMetricsCodeOnlyThenExternal: without a token or coverage reports the
// view has the code metrics and says what each empty indicator needs; a
// report handed to the workspace and GitHub data fill it in.
func TestMetricsCodeOnlyThenExternal(t *testing.T) {
	c := setup(t)
	tn := tenantWithGateway(t, c)
	base := "/api/workspaces/" + tn.ws
	get := func(q string) metricsView {
		t.Helper()
		var v metricsView
		tn.c.json(base+"/metrics"+q, &v)
		return v
	}
	v := get("")
	if len(v.Code.Repos) == 0 || v.Code.Repos[0].AvgComplexity == nil || !v.CanUpload {
		t.Fatalf("code metrics missing: %+v", v.Code.Repos)
	}
	if v.source("code") != "ok" || v.source("github") != "sin_conexion" || v.source("coverage") != "sin_datos" {
		t.Errorf("sources: %+v", v.Sources)
	}
	for _, d := range v.Delivery.DORA {
		if d.Value != nil || d.State != "sin_conexion" || d.Needs == "" || d.Why == "" {
			t.Errorf("%s: %+v", d.Key, d)
		}
	}
	for _, q := range []string{"?period=30", "?period=365", "?repos=api-gateway", "?team=nobody", "?repos=nope"} {
		if code, out := tn.c.do("GET", base+"/metrics"+q, ""); code != 200 {
			t.Errorf("%s → %d %.200s", q, code, out)
		}
	}
	if w := get("?period=365"); w.Code.HotspotDays == 0 || w.Code.Hotspots == nil {
		t.Errorf("hotspots: %+v", w.Code)
	}
	if w := get("?repos=nope"); len(w.Code.Repos) != 0 || w.Code.Repos == nil || w.Code.Hotspots == nil {
		t.Errorf("empty selection: %+v", w.Code)
	}

	// Coverage: a report, a figure, garbage, someone else, removal.
	put := func(cl *client, ws, body string) (int, string) {
		code, out := cl.do("PUT", "/api/workspaces/"+ws+"/coverage", body)
		return code, string(out)
	}
	lcov, _ := json.Marshal(map[string]string{"repo": "api-gateway", "name": "lcov.info", "report": "SF:a\nLF:10\nLH:8\nend_of_record\n"})
	if code, out := put(tn.c, tn.ws, string(lcov)); code != 200 {
		t.Fatalf("upload: %d %s", code, out)
	}
	cov := func(v metricsView) (*float64, string, string) {
		for _, r := range v.Code.Repos {
			if r.Repo == "api-gateway" {
				return r.Coverage, r.CoverageSource, strings.Join(r.Flags, ",")
			}
		}
		return nil, "", ""
	}
	if p, src, flags := cov(get("")); p == nil || *p != 80 || !strings.HasPrefix(src, "informe cargado") || strings.Contains(flags, "coverage") {
		t.Errorf("after upload: %v %q %q", p, src, flags)
	}
	if code, out := put(tn.c, tn.ws, `{"repo":"api-gateway","pct":12.5}`); code != 200 {
		t.Fatalf("pct: %d %s", code, out)
	}
	v = get("")
	if p, _, flags := cov(v); p == nil || *p != 12.5 || !strings.Contains(flags, "coverage") {
		t.Errorf("after pct: %v %q", p, flags)
	}
	if v.source("coverage") == "sin_datos" {
		t.Errorf("coverage source: %+v", v.Sources)
	}
	for body, want := range map[string]int{
		`{"repo":"api-gateway","report":"hello"}`: 422,
		`{"repo":"api-gateway","pct":140}`:        400,
		`{"repo":"not-mine","pct":50}`:            400,
		`{"pct":50}`:                              400,
		`nope`:                                    400,
	} {
		if code, out := put(tn.c, tn.ws, body); code != want {
			t.Errorf("%s → %d, want %d (%s)", body, code, want, out)
		}
	}
	other := newTenant(t, c, "o")
	if code, _ := put(other.c, tn.ws, `{"repo":"api-gateway","pct":99}`); code == 200 {
		t.Error("another user changed the coverage")
	}
	if code, _ := put(tn.c, "acme", `{"repo":"api-gateway","pct":99}`); code != 403 {
		t.Errorf("demo workspace: %d", code)
	}
	if code, _ := put(tn.c, tn.ws, `{"repo":"api-gateway"}`); code != 200 {
		t.Error("remove failed")
	}
	if p, _, _ := cov(get("")); p != nil {
		t.Errorf("after removal: %v", *p)
	}

	// GitHub data arrives with the next analysis.
	now := time.Now().UTC()
	type m = map[string]any
	var deploys, prs []m
	for i := 0; i < 12; i++ {
		at := now.Add(-time.Duration(i*5*24+2) * time.Hour)
		deploys = append(deploys, m{"repo": "api-gateway", "at": at, "source": "releases"})
		created := at.Add(-30 * time.Hour)
		prs = append(prs, m{"repo": "api-gateway", "number": i + 1, "title": "feat", "created_at": created, "first_review": created.Add(3 * time.Hour), "merged_at": at.Add(-2 * time.Hour), "size": 120})
	}
	del, _ := json.Marshal(m{"fetched_at": now, "available": true, "deploys": deploys, "prs": prs, "incidents": []m{}, "sources": m{}, "errors": m{}})
	if _, err := c.srv.Store.Pool.Exec(context.Background(), `UPDATE workspace_results SET data = jsonb_set(data, '{delivery}', $2::jsonb)
		WHERE id = (SELECT wr.id FROM workspace_results wr JOIN workspaces w ON w.id = wr.workspace_id WHERE w.slug = $1 ORDER BY wr.id DESC LIMIT 1)`, tn.ws, string(del)); err != nil {
		t.Fatal(err)
	}
	// The result is cached by id: a new session of the server reads it again.
	v30, v365 := metricsView{}, metricsView{}
	fresh := setup(t)
	cl := &client{t: t, srv: fresh.srv, cookie: tn.c.cookie}
	cl.json(base+"/metrics?period=30", &v30)
	cl.json(base+"/metrics?period=365", &v365)
	if v30.source("github") != "ok" || v30.Delivery.PRs.State != "ok" {
		t.Fatalf("github: %+v %+v", v30.Sources, v30.Delivery.PRs)
	}
	by := func(v metricsView, k string) string {
		for _, d := range v.Delivery.DORA {
			if d.Key == k {
				if d.Value == nil {
					return d.State
				}
				return fmt.Sprintf("%s %.3f", d.State, *d.Value)
			}
		}
		return ""
	}
	if !strings.HasPrefix(by(v30, "deploy_frequency"), "ok") || !strings.HasPrefix(by(v30, "lead_time"), "ok") {
		t.Errorf("30d: %s · %s", by(v30, "deploy_frequency"), by(v30, "lead_time"))
	}
	if v30.Delivery.PRs.Samples >= v365.Delivery.PRs.Samples {
		t.Errorf("the period does not change the PR sample: %d vs %d", v30.Delivery.PRs.Samples, v365.Delivery.PRs.Samples)
	}
	if by(v30, "time_to_restore") != "sin_datos" {
		t.Errorf("ttr: %s", by(v30, "time_to_restore"))
	}
	var none metricsView
	cl.json(base+"/metrics?repos=nope", &none)
	if s := by(none, "deploy_frequency"); s != "sin_datos" {
		t.Errorf("filtered out: %s", s)
	}
}
