package codemetrics

import (
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// 25 copies of one warning are one problem: the score cannot drop to 0
// because a pattern repeats.
func TestHealthCapsRepeatedRule(t *testing.T) {
	var fs []model.Finding
	for i := 0; i < 25; i++ {
		fs = append(fs, model.Finding{Rule: "no-timeout", Severity: model.SevMedium})
	}
	for i := 0; i < 40; i++ {
		fs = append(fs, model.Finding{Rule: "complexity", Severity: model.SevLow})
	}
	score, why := Health(model.CodeMetrics{}, model.GitStats{}, fs)
	if score != 100-12-3 {
		t.Fatalf("score = %d (%v)", score, why)
	}
	if len(why) != 2 || why[1] != "no-timeout ×25 (−12)" {
		t.Errorf("why = %q", why)
	}
}
