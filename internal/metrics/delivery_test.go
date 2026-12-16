package metrics

import (
	"testing"
	"time"
)

func tp(t time.Time) *time.Time { return &t }

func TestNoDataMeansNil(t *testing.T) {
	d := ComputeDelivery(DeliveryRaw{}, time.Now(), 30, nil)
	for _, c := range d.DORA {
		if c.Value != nil {
			t.Errorf("%s invented a value", c.Key)
		}
	}
	if d.PRs.CycleDays != nil || d.PRs.FirstReviewHours != nil {
		t.Error("PR flow invented values")
	}
}

func TestDeliveryBasics(t *testing.T) {
	now := time.Date(2026, 6, 30, 0, 0, 0, 0, time.UTC)
	raw := DeliveryRaw{Available: true}
	for i := 0; i < 30; i++ {
		raw.Deploys = append(raw.Deploys, Deploy{Repo: "a", At: now.Add(-time.Duration(i)*24*time.Hour - time.Hour), Source: "releases"})
	}
	for i := 0; i < 5; i++ {
		c := now.Add(-time.Duration(48+i*24) * time.Hour)
		raw.PRs = append(raw.PRs, PR{Repo: "a", Title: "feat", CreatedAt: c, FirstReview: tp(c.Add(2 * time.Hour)), MergedAt: tp(c.Add(24 * time.Hour)), Size: 100})
	}
	raw.PRs = append(raw.PRs, PR{Repo: "a", Title: "Revert x", CreatedAt: now.Add(-50 * time.Hour), MergedAt: tp(now.Add(-49*time.Hour - 30*time.Minute))})
	raw.PRs = append(raw.PRs, PR{Repo: "a", Open: true, CreatedAt: now.Add(-10 * 24 * time.Hour)})
	d := ComputeDelivery(raw, now, 30, nil)
	if d.DORA[0].Value == nil || d.DORA[0].Level != "Élite" {
		t.Fatalf("freq %+v", d.DORA[0])
	}
	if d.DORA[2].Value == nil || *d.DORA[2].Value <= 0 {
		t.Fatalf("cfr %+v", d.DORA[2])
	}
	if d.PRs.StaleOpen != 1 || d.PRs.FirstReviewHours == nil || *d.PRs.FirstReviewHours != 2 {
		t.Fatalf("prs %+v", d.PRs)
	}
	if d.DORA[3].Value != nil {
		t.Fatal("no incidents must mean no TTR")
	}
}

func TestParseCoverage(t *testing.T) {
	if v := ParseCoverage("lcov.info", []byte("SF:a\nLF:10\nLH:7\nend_of_record\nSF:b\nLF:10\nLH:9\n")); v == nil || *v != 80 {
		t.Fatalf("lcov %v", v)
	}
	if v := ParseCoverage("coverage.xml", []byte(`<?xml?><coverage line-rate="0.613" branch-rate="0">`)); v == nil || *v != 61.3 {
		t.Fatalf("cobertura %v", v)
	}
	if v := ParseCoverage("jacoco.xml", []byte(`<report><counter type="LINE" missed="46" covered="54"/></report>`)); v == nil || *v != 54 {
		t.Fatalf("jacoco %v", v)
	}
	if v := ParseCoverage("x.txt", []byte("nothing")); v != nil {
		t.Fatal("invented coverage")
	}
}
