package metrics

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Deploy is a deployment-like event (deployment, release or workflow run).
type Deploy struct {
	Repo   string    `json:"repo"`
	At     time.Time `json:"at"`
	SHA    string    `json:"sha,omitempty"`
	Name   string    `json:"name,omitempty"`
	Source string    `json:"source"` // deployments | releases | workflows
}

// PR is a pull request with the timestamps the metrics need.
type PR struct {
	Repo        string     `json:"repo"`
	Number      int        `json:"number"`
	Title       string     `json:"title"`
	Labels      []string   `json:"labels,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	FirstCommit *time.Time `json:"first_commit,omitempty"`
	FirstReview *time.Time `json:"first_review,omitempty"`
	MergedAt    *time.Time `json:"merged_at,omitempty"`
	ClosedAt    *time.Time `json:"closed_at,omitempty"`
	MergeSHA    string     `json:"merge_sha,omitempty"`
	Size        int        `json:"size"` // additions + deletions
	Open        bool       `json:"open"`
}

// Incident is an issue labeled as incident.
type Incident struct {
	Repo     string     `json:"repo"`
	OpenedAt time.Time  `json:"opened_at"`
	ClosedAt *time.Time `json:"closed_at,omitempty"`
}

// DeliveryRaw is what the worker fetches from the GitHub API.
type DeliveryRaw struct {
	FetchedAt time.Time         `json:"fetched_at"`
	Deploys   []Deploy          `json:"deploys"`
	PRs       []PR              `json:"prs"`
	Incidents []Incident        `json:"incidents"`
	Sources   map[string]string `json:"sources"` // repo -> deploy source used
	Errors    map[string]string `json:"errors"`  // repo -> why data is missing
	Available bool              `json:"available"`
}

// Card is a DORA card. Nil values mean "sin datos suficientes".
type Card struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Value    *float64 `json:"value"`
	Display  string   `json:"display"`
	Level    string   `json:"level,omitempty"` // Élite | Alto | Medio | Bajo
	Previous *float64 `json:"previous"`
	Delta    string   `json:"delta,omitempty"`
	Better   *bool    `json:"better,omitempty"` // the change is an improvement
	Source   string   `json:"source"`
	Note     string   `json:"note,omitempty"`
	// Needs says what feeds the indicator; State, whether it has it:
	// "ok", "sin_conexion" (the analysis could not read GitHub) or
	// "sin_datos" (it could, and there is not enough to compute it), with
	// Why in words.
	Needs string `json:"needs"`
	State string `json:"state"`
	Why   string `json:"why,omitempty"`
}

// PRFlow is the pull-request flow block.
type PRFlow struct {
	FirstReviewHours *float64 `json:"first_review_hours"`
	CycleDays        *float64 `json:"cycle_days"`
	AvgSize          *float64 `json:"avg_size"`
	StaleOpen        int      `json:"stale_open"`
	StaleTopRepo     string   `json:"stale_top_repo,omitempty"`
	StaleTopCount    int      `json:"stale_top_count,omitempty"`
	Samples          int      `json:"samples"`
	Needs            string   `json:"needs"`
	State            string   `json:"state"`
	Why              string   `json:"why,omitempty"`
}

// Delivery is the computed delivery block for a period.
type Delivery struct {
	PeriodDays int    `json:"period_days"`
	DORA       []Card `json:"dora"`
	PRs        PRFlow `json:"prs"`
	Available  bool   `json:"available"`
	Reason     string `json:"reason,omitempty"`
}

var failureRe = regexp.MustCompile(`(?i)\b(revert|hotfix|rollback|roll back)\b`)

// States of an indicator fed by an external source.
const (
	StateOK           = "ok"
	StateNoConnection = "sin_conexion"
	StateNoData       = "sin_datos"
)

// NoConnection explains an analysis that did not read the GitHub API.
const NoConnection = "El análisis no leyó la API de GitHub: son repos de demostración o locales, o la sesión no tiene un token con acceso a ellos."

// ComputeDelivery computes the DORA cards and PR flow for the period ending
// at now, restricted to repos (nil = all).
func ComputeDelivery(raw DeliveryRaw, now time.Time, days int, repos map[string]bool) Delivery {
	d := Delivery{PeriodDays: days, Available: raw.Available}
	if !raw.Available {
		d.Reason = NoConnection
	}
	in := func(r string) bool { return repos == nil || repos[r] }
	period := time.Duration(days) * 24 * time.Hour
	cur := [2]time.Time{now.Add(-period), now}
	prev := [2]time.Time{now.Add(-2 * period), now.Add(-period)}
	within := func(t time.Time, w [2]time.Time) bool { return !t.Before(w[0]) && t.Before(w[1]) }

	var deploys []Deploy
	sources := map[string]bool{}
	for _, x := range raw.Deploys {
		if in(x.Repo) {
			deploys = append(deploys, x)
			sources[x.Source] = true
		}
	}
	sort.Slice(deploys, func(i, j int) bool { return deploys[i].At.Before(deploys[j].At) })
	var prs []PR
	for _, p := range raw.PRs {
		if in(p.Repo) {
			prs = append(prs, p)
		}
	}
	srcLabel := sourceLabel(sources)

	// Deployment frequency (per day).
	count := func(w [2]time.Time) int {
		n := 0
		for _, x := range deploys {
			if within(x.At, w) {
				n++
			}
		}
		return n
	}
	freq := Card{Key: "deploy_frequency", Label: "Frecuencia de despliegue", Source: srcLabel}
	if c := count(cur); c > 0 {
		v := float64(c) / float64(days)
		freq.Value = &v
		freq.Display = fmtFreq(v)
		freq.Level = levelFreq(v)
		if p := count(prev); p > 0 {
			pv := float64(p) / float64(days)
			freq.Previous = &pv
			freq.Delta = pctDelta(v, pv)
			freq.Better = boolp(v >= pv)
		}
	}
	d.DORA = append(d.DORA, freq)

	// Lead time: first commit of the PR to the deploy that includes it
	// (first deploy after merge in the same repo). Without deploys: to merge.
	lead := func(w [2]time.Time) (*float64, bool) {
		var xs []float64
		toDeploy := len(deploys) > 0
		for _, p := range prs {
			if p.MergedAt == nil || !within(*p.MergedAt, w) {
				continue
			}
			start := p.CreatedAt
			if p.FirstCommit != nil {
				start = *p.FirstCommit
			}
			end := *p.MergedAt
			if toDeploy {
				found := false
				for _, x := range deploys {
					if x.Repo == p.Repo && !x.At.Before(*p.MergedAt) {
						end, found = x.At, true
						break
					}
				}
				if !found {
					continue
				}
			}
			xs = append(xs, end.Sub(start).Hours()/24)
		}
		if len(xs) < 3 {
			return nil, toDeploy
		}
		m := median(xs)
		return &m, toDeploy
	}
	lt := Card{Key: "lead_time", Label: "Lead time de cambios", Source: "pull requests"}
	if v, toDeploy := lead(cur); v != nil {
		lt.Value = v
		lt.Display = fmtDays(*v)
		lt.Level = levelLead(*v)
		if toDeploy {
			lt.Source = "pull requests y " + srcLabel
		} else {
			lt.Note = "hasta el merge: no hay despliegues registrados"
		}
		if p, _ := lead(prev); p != nil {
			lt.Previous = p
			lt.Delta = absDelta(*v-*p, "días")
			lt.Better = boolp(*v <= *p)
		}
	}
	d.DORA = append(d.DORA, lt)

	// Change failure rate: deploys followed by a revert/hotfix/rollback PR
	// merged before the next deploy of the same repo.
	cfr := func(w [2]time.Time) *float64 {
		total, failed := 0, 0
		for i, x := range deploys {
			if !within(x.At, w) {
				continue
			}
			total++
			next := now
			for _, y := range deploys[i+1:] {
				if y.Repo == x.Repo {
					next = y.At
					break
				}
			}
			for _, p := range prs {
				if p.Repo == x.Repo && p.MergedAt != nil && p.MergedAt.After(x.At) && p.MergedAt.Before(next) && isFailureFix(p) {
					failed++
					break
				}
			}
		}
		if total < 3 {
			return nil
		}
		v := math.Round(float64(failed) * 100 / float64(total))
		return &v
	}
	cf := Card{Key: "change_failure_rate", Label: "Tasa de fallo de cambios", Source: srcLabel + " y PRs de revert/hotfix/rollback"}
	if v := cfr(cur); v != nil {
		cf.Value = v
		cf.Display = fmt.Sprintf("%.0f %%", *v)
		cf.Level = levelCFR(*v)
		if p := cfr(prev); p != nil {
			cf.Previous = p
			cf.Delta = fmt.Sprintf("%s %.0f pp", arrow(*v-*p), math.Abs(*v-*p))
			cf.Better = boolp(*v <= *p)
		}
	}
	d.DORA = append(d.DORA, cf)

	// Time to restore: incident issues, open to close (median minutes).
	ttr := func(w [2]time.Time) *float64 {
		var xs []float64
		for _, inc := range raw.Incidents {
			if in(inc.Repo) && inc.ClosedAt != nil && within(*inc.ClosedAt, w) {
				xs = append(xs, inc.ClosedAt.Sub(inc.OpenedAt).Minutes())
			}
		}
		if len(xs) == 0 {
			return nil
		}
		m := median(xs)
		return &m
	}
	tr := Card{Key: "time_to_restore", Label: "Tiempo de restauración", Source: "issues con etiqueta incident"}
	if v := ttr(cur); v != nil {
		tr.Value = v
		tr.Display = fmtMinutes(*v)
		tr.Level = levelTTR(*v)
		if p := ttr(prev); p != nil {
			tr.Previous = p
			tr.Delta = fmt.Sprintf("%s %s", arrow(*v-*p), fmtMinutes(math.Abs(*v-*p)))
			tr.Better = boolp(*v <= *p)
		}
	}
	d.DORA = append(d.DORA, tr)

	// PR flow.
	var review, cycle, size []float64
	stale := map[string]int{}
	for _, p := range prs {
		if p.Open {
			if now.Sub(p.CreatedAt) > 7*24*time.Hour {
				d.PRs.StaleOpen++
				stale[p.Repo]++
			}
			continue
		}
		if p.MergedAt == nil || !within(*p.MergedAt, cur) {
			continue
		}
		d.PRs.Samples++
		if p.FirstReview != nil {
			review = append(review, p.FirstReview.Sub(p.CreatedAt).Hours())
		}
		start := p.CreatedAt
		if p.FirstCommit != nil {
			start = *p.FirstCommit
		}
		cycle = append(cycle, p.MergedAt.Sub(start).Hours()/24)
		size = append(size, float64(p.Size))
	}
	if len(review) >= 3 {
		v := median(review)
		d.PRs.FirstReviewHours = &v
	}
	if len(cycle) >= 3 {
		v := median(cycle)
		d.PRs.CycleDays = &v
	}
	if len(size) >= 3 {
		v := math.Round(mean(size))
		d.PRs.AvgSize = &v
	}
	// What each indicator is fed by, and why it is empty when it is.
	inPeriod := func(xs []PR) int {
		n := 0
		for _, p := range xs {
			if p.MergedAt != nil && within(*p.MergedAt, cur) {
				n++
			}
		}
		return n
	}
	merged, deployed := inPeriod(prs), count(cur)
	needs := map[string]string{
		"deploy_frequency":    "Deployments de GitHub; si no hay, releases; si no, ejecuciones de un workflow de despliegue.",
		"lead_time":           "Pull requests fusionados (primer commit → despliegue que lo incluye, o → merge si no hay despliegues).",
		"change_failure_rate": "Despliegues y pull requests de revert, hotfix o rollback fusionados después de cada uno.",
		"time_to_restore":     "Issues de GitHub con la etiqueta de incidente, de abierto a cerrado.",
	}
	empty := map[string]string{
		"deploy_frequency":    "GitHub está conectado, pero no hay deployments, releases ni ejecuciones de un workflow de despliegue en el periodo.",
		"lead_time":           fmt.Sprintf("GitHub está conectado, pero hay %d pull requests fusionados en el periodo; hacen falta al menos 3.", merged),
		"change_failure_rate": fmt.Sprintf("GitHub está conectado, pero hay %d despliegues en el periodo; hacen falta al menos 3.", deployed),
		"time_to_restore":     "GitHub está conectado, pero ningún issue con la etiqueta de incidente se cerró en el periodo.",
	}
	for i := range d.DORA {
		c := &d.DORA[i]
		c.Needs = needs[c.Key]
		switch {
		case c.Value != nil:
			c.State = StateOK
		case !raw.Available:
			c.State, c.Why = StateNoConnection, NoConnection
		default:
			c.State, c.Why = StateNoData, empty[c.Key]
		}
	}
	d.PRs.Needs = "Pull requests de GitHub: fecha de la primera revisión, del merge y tamaño."
	switch {
	case d.PRs.Samples >= 3:
		d.PRs.State = StateOK
	case !raw.Available:
		d.PRs.State, d.PRs.Why = StateNoConnection, NoConnection
	default:
		d.PRs.State, d.PRs.Why = StateNoData, fmt.Sprintf("GitHub está conectado, pero hay %d pull requests fusionados en el periodo; hacen falta al menos 3.", d.PRs.Samples)
	}
	for r, n := range stale {
		if n > d.PRs.StaleTopCount || (n == d.PRs.StaleTopCount && r < d.PRs.StaleTopRepo) {
			d.PRs.StaleTopRepo, d.PRs.StaleTopCount = r, n
		}
	}
	return d
}

func isFailureFix(p PR) bool {
	if failureRe.MatchString(p.Title) {
		return true
	}
	for _, l := range p.Labels {
		if failureRe.MatchString(l) || strings.EqualFold(l, "incident") {
			return true
		}
	}
	return false
}

func sourceLabel(s map[string]bool) string {
	var out []string
	for _, k := range []string{"deployments", "releases", "workflows"} {
		if s[k] {
			out = append(out, map[string]string{"deployments": "GitHub Deployments", "releases": "Releases", "workflows": "workflows de deploy"}[k])
		}
	}
	if len(out) == 0 {
		return "GitHub Deployments, Releases o workflows de deploy"
	}
	return strings.Join(out, ", ")
}

func boolp(b bool) *bool { return &b }

func median(xs []float64) float64 {
	s := append([]float64{}, xs...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

func mean(xs []float64) float64 {
	t := 0.0
	for _, x := range xs {
		t += x
	}
	return t / float64(len(xs))
}

func arrow(d float64) string {
	if d >= 0 {
		return "▲"
	}
	return "▼"
}

func pctDelta(v, p float64) string {
	return fmt.Sprintf("%s %.0f %%", arrow(v-p), math.Abs((v-p)/p*100))
}

func absDelta(d float64, unit string) string {
	return fmt.Sprintf("%s %s %s", arrow(d), es1(math.Abs(d)), unit)
}

// es1 formats with one decimal and a decimal comma.
func es1(v float64) string { return strings.Replace(fmt.Sprintf("%.1f", v), ".", ",", 1) }

func fmtFreq(perDay float64) string {
	switch {
	case perDay >= 1:
		return es1(perDay) + " / día"
	case perDay*7 >= 1:
		return es1(perDay*7) + " / semana"
	default:
		return es1(perDay*30) + " / mes"
	}
}

func fmtDays(d float64) string {
	if d < 1 {
		return es1(d*24) + " h"
	}
	return es1(d) + " días"
}

func fmtMinutes(m float64) string {
	switch {
	case m < 60:
		return fmt.Sprintf("%.0f min", m)
	case m < 48*60:
		return es1(m/60) + " h"
	default:
		return es1(m/1440) + " días"
	}
}

// DORA performance levels (State of DevOps thresholds).
func levelFreq(perDay float64) string {
	switch {
	case perDay >= 1:
		return "Élite"
	case perDay >= 1.0/7:
		return "Alto"
	case perDay >= 1.0/30:
		return "Medio"
	}
	return "Bajo"
}

func levelLead(days float64) string {
	switch {
	case days < 1:
		return "Élite"
	case days <= 7:
		return "Alto"
	case days <= 30:
		return "Medio"
	}
	return "Bajo"
}

func levelCFR(pct float64) string {
	switch {
	case pct <= 5:
		return "Élite"
	case pct <= 10:
		return "Alto"
	case pct <= 15:
		return "Medio"
	}
	return "Bajo"
}

func levelTTR(min float64) string {
	switch {
	case min < 60:
		return "Élite"
	case min < 24*60:
		return "Alto"
	case min < 7*24*60:
		return "Medio"
	}
	return "Bajo"
}
