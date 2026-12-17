package detect

import (
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/sdk"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// Work that starts without a request. A service is more than its endpoints:
// hosted services, workers and Temporal workflows are entry points too, and
// each one gets its own sequence diagram.

func jobName(class, method string) string {
	if class != "" && method != "" {
		return class + "." + method
	}
	return class + method
}

// backgroundJobs records .NET hosted services (BackgroundService.ExecuteAsync,
// IHostedService.StartAsync) and the workflows and activities a Go worker
// registers with Temporal.
func (d *detector) backgroundJobs() {
	// A hosted service that is already an entry (a Kafka consumer loop in
	// ExecuteAsync) is that entry, not a second one.
	taken := map[string]bool{}
	for _, e := range d.out.Entries {
		if e.HandlerFunc != "" {
			taken[e.HandlerFunc] = true
		}
	}
	for _, cl := range d.in.Facts.Classes {
		if !strings.HasSuffix(cl.Path, ".cs") || symbols.IsTestPath(cl.Path) {
			continue
		}
		method := ""
		for _, b := range cl.Bases {
			switch lastSeg(b) {
			case "BackgroundService":
				method = "ExecuteAsync"
			case "IHostedService", "IHostedLifecycleService":
				if method == "" {
					method = "StartAsync"
				}
			}
		}
		if method == "" {
			continue
		}
		if id := d.findFunc(method, cl.Path, cl.Name); id != "" && !taken[id] {
			d.addEntry(model.Entry{Kind: model.EntryJob, Schedule: "servicio en segundo plano", Handler: jobName(cl.Name, method), HandlerFunc: id,
				Framework: ".NET hosted service", Evidence: d.ev(cl.Path, cl.Line)})
		}
	}
	for _, c := range d.in.Facts.Calls {
		if !strings.HasSuffix(c.Path, ".go") || symbols.IsTestPath(c.Path) {
			continue
		}
		what := ""
		switch c.Name {
		case "RegisterWorkflow", "RegisterWorkflowWithOptions":
			what = "workflow de Temporal"
		case "RegisterActivity", "RegisterActivityWithOptions":
			what = "actividad de Temporal"
		default:
			continue
		}
		if lib, _, ok := d.goLib(c); !ok || lib.Kind != "temporal" || lib.Cat != sdk.CatAPI {
			continue
		}
		if name, id := d.consumerHandler(c); id != "" && id != c.Func && !taken[id] {
			d.addEntry(model.Entry{Kind: model.EntryJob, Schedule: what, Handler: name, HandlerFunc: id, Framework: "Temporal", Evidence: d.ev(c.Path, c.Line)})
		}
	}
}
