// Package findings applies deterministic rules to the detected entries,
// outbounds and code to flag architectural risks. Each finding carries its
// evidence; nothing is reported without a file and line.
package findings

import (
	"fmt"
	"github.com/arturoeanton/repo-atlas/internal/analysis/inventory"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/detect"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// Input bundles what the rules need for one repo.
type Input struct {
	Repo      string
	Kind      string
	Inv       model.Inventory
	Facts     model.Facts
	Entries   []model.Entry
	Outbounds []model.Outbound
	Sources   map[string][]byte
}

var (
	timeoutRe = regexp.MustCompile(`(?i)(timeout|deadline|WithTimeout|withDeadline|AbortSignal|signal\s*:|CancellationTokenSource|CancelAfter)`)
	outboxRe  = regexp.MustCompile(`(?i)outbox`)
	dlqRe     = regexp.MustCompile(`(?i)(dlq|dead[._ -]?letter|DeadLetter|RetryableTopic|retry[._-]?topic|ErrorHandlingDeserializer|DefaultErrorHandler)`)
	protoVer  = regexp.MustCompile(`\.v\d+(alpha\d*|beta\d*)?$`)
)

// ComplexityThreshold is the cyclomatic complexity from which a function is
// reported; MaxComplexityFindings caps how many per repo (worst first).
const (
	ComplexityThreshold   = 15
	MaxComplexityFindings = 10
)

func id(repo, rule string, ev model.Evidence) string {
	return fmt.Sprintf("%s:finding:%s:%s:%d", repo, rule, ev.Path, ev.Line)
}

// Run returns the findings for one repo.
func Run(in Input) []model.Finding {
	var out []model.Finding
	add := func(rule, sev, title string, ev model.Evidence, funcID string) {
		out = append(out, model.Finding{ID: id(in.Repo, rule, ev), Repo: in.Repo, Rule: rule, Severity: sev, Title: title, Evidence: ev, FuncID: funcID, NodeID: "repo:" + in.Repo})
	}
	funcs := map[string]model.Function{}
	for _, f := range in.Facts.Functions {
		funcs[f.ID] = f
	}
	body := func(funcID string) string {
		f, ok := funcs[funcID]
		if !ok {
			return ""
		}
		return symbols.FuncBody(in.Sources[f.Path], f)
	}
	anyOutbox := false
	anyDLQ := false
	for _, b := range in.Sources {
		if outboxRe.Match(b) {
			anyOutbox = true
		}
		if dlqRe.Match(b) {
			anyDLQ = true
		}
	}

	// R1: write to the database and publish an event in the same function without an outbox.
	byFunc := map[string][]model.Outbound{}
	var funcOrder []string
	for _, o := range in.Outbounds {
		if _, ok := byFunc[o.FromFunc]; !ok {
			funcOrder = append(funcOrder, o.FromFunc)
		}
		byFunc[o.FromFunc] = append(byFunc[o.FromFunc], o)
	}
	sort.Strings(funcOrder)
	for _, fid := range funcOrder {
		os := byFunc[fid]
		if fid == "" || anyOutbox {
			continue
		}
		var write, prod *model.Outbound
		for i := range os {
			o := os[i]
			if o.Kind == model.OutDB && (o.Access == "write" || o.Access == "" && detect.IsDBWrite(o.Method)) && write == nil {
				write = &os[i]
			}
			if o.Kind == model.OutProduce && prod == nil {
				prod = &os[i]
			}
		}
		if write != nil && prod != nil {
			add("dual-write", model.SevHigh,
				fmt.Sprintf("Escribe en BD y publica en %s (%s) sin outbox: riesgo de doble escritura.", brokerName(prod.Broker), prod.Topic),
				write.Evidence, fid)
		}
	}

	// R2: synchronous calls without timeout or deadline (backend only). An
	// HTTP call is reported when the code shows its client has none (see
	// timeoutOf), once per function: ten calls through the same client are
	// one problem, not ten.
	if in.Kind != model.KindFrontend {
		reported := map[string]bool{}
		browser := map[string]bool{}
		roots := inventory.NodeRoots(in.Inv.Manifests)
		for p, b := range in.Sources {
			if isBrowserScript(p, b, roots) {
				browser[p] = true
			}
		}
		for _, o := range in.Outbounds {
			if (o.Kind != model.OutHTTP && (o.Kind != model.OutGRPC || o.RPC == "")) || o.FromFunc == "" {
				continue
			}
			if reported[o.FromFunc] || browser[o.Evidence.Path] || symbols.IsTestPath(o.Evidence.Path) {
				continue
			}
			b := body(o.FromFunc)
			if timeoutRe.MatchString(b) {
				continue
			}
			what := "Cliente HTTP sin timeout configurado"
			if o.Kind == model.OutGRPC {
				what = fmt.Sprintf("Llamada gRPC %s sin deadline configurado", o.RPC)
			} else {
				c, ok := httpCallOf(in.Facts.Calls, o)
				if !ok || timeoutOf(c, b, in.Sources) != timeoutMissing {
					continue
				}
				if c.Line != o.Evidence.Line {
					o.Evidence = model.Evidence{Repo: o.Evidence.Repo, Path: c.Path, Line: c.Line}
				}
			}
			reported[o.FromFunc] = true
			add("no-timeout", model.SevMedium, what+".", o.Evidence, o.FromFunc)
		}
	}

	// R3: consumers without DLQ or retry policy.
	if !anyDLQ {
		for _, e := range in.Entries {
			if e.Kind == model.EntryConsumer {
				add("consumer-no-dlq", model.SevMedium,
					fmt.Sprintf("Consume %s sin DLQ ni política de reintentos visible: un mensaje que falla se pierde o bloquea la partición.", e.Topic),
					e.Evidence, e.HandlerFunc)
			}
		}
	}

	// R4: unversioned proto packages.
	for _, p := range in.Facts.Protos {
		if p.Package != "" && !protoVer.MatchString(p.Package) && len(p.Services)+len(p.Messages) > 0 {
			add("contract-unversioned", model.SevMedium,
				fmt.Sprintf("El paquete %s no tiene versión (p. ej. %s.v1): cualquier cambio afecta a todos los consumidores.", p.Package, p.Package),
				model.Evidence{Repo: in.Repo, Path: p.Path, Line: 3}, "")
		}
	}

	// R5: very complex functions — only the worst ones, so a big codebase
	// doesn't drown the real findings (or its health score) in hundreds of them.
	var complex []model.Function
	for _, f := range in.Facts.Functions {
		if f.Complexity >= ComplexityThreshold && !f.Test {
			complex = append(complex, f)
		}
	}
	sort.SliceStable(complex, func(i, j int) bool {
		if complex[i].Complexity != complex[j].Complexity {
			return complex[i].Complexity > complex[j].Complexity
		}
		return complex[i].Path+fmt.Sprint(complex[i].Start) < complex[j].Path+fmt.Sprint(complex[j].Start)
	})
	if len(complex) > MaxComplexityFindings {
		complex = complex[:MaxComplexityFindings]
	}
	for _, f := range complex {
		add("complexity", model.SevLow, fmt.Sprintf("%s tiene complejidad ciclomática %d.", f.Name, f.Complexity),
			model.Evidence{Repo: in.Repo, Path: f.Path, Line: f.Start, LineEnd: f.End}, f.ID)
	}

	// R6: no CODEOWNERS.
	if len(in.Inv.CodeOwners) == 0 {
		add("no-codeowners", model.SevLow, "El repositorio no tiene CODEOWNERS: no hay dueños declarados.", model.Evidence{Repo: in.Repo, Path: "CODEOWNERS"}, "")
	}
	return out
}

func brokerName(b string) string {
	switch b {
	case "kafka":
		return "Kafka"
	case "rabbitmq":
		return "RabbitMQ"
	case "sqs":
		return "SQS"
	case "nats":
		return "NATS"
	case "redis":
		return "Redis"
	case "celery":
		return "Celery"
	case "bullmq":
		return "BullMQ"
	}
	return b
}

// Strip removes duplicates by ID.
func Strip(fs []model.Finding) []model.Finding {
	seen := map[string]bool{}
	var out []model.Finding
	for _, f := range fs {
		if !seen[f.ID] {
			seen[f.ID] = true
			out = append(out, f)
		}
	}
	return out
}

var _ = strings.TrimSpace
