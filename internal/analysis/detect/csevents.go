package detect

import (
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/sdk"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// Typed message buses of C#.
//
// A .NET service rarely calls the broker where it publishes: it hands an
// event object to a bus («eventBus.PublishAsync(new OrderStarted(…))») and
// registers a handler per event type («AddSubscription<OrderStarted,
// OrderStartedHandler>()», «class X : IConsumer<OrderStarted>»). The type of
// the event is the name of the message, and it is what the broker routes by.
//
// Three things are read from the code:
//   - the bus the repo writes itself: a class of a project that uses a
//     broker's SDK, with a method «Publish…(EventBase e)». Every type that
//     derives from EventBase is a message of that broker;
//   - the buses of libraries (MassTransit, NServiceBus, Rebus, CAP, Wolverine);
//   - the subscriptions and the handler classes.

var (
	csPublishSigRe = regexp.MustCompile(`(?m)\b(?:Task|ValueTask|void)\s+(?:Publish|Send|Enqueue|Dispatch|Raise|Emit)\w*\s*\(\s*(?:\[[^\]]*\]\s*)?([A-Z][\w.]*)\s+@?\w+\s*[,)]`)
	csSubscribeRe  = regexp.MustCompile(`\b(?:Add)?(?:Subscri(?:be|ption)|Consumer|Handler)s?\s*<\s*([\w.]+)\s*,\s*([\w.]+)\s*>\s*\(`)
	csHandlerOfRe  = regexp.MustCompile(`\b(?:class|record)\s+(\w+)[^{;]*?:\s*[^{;]*?\b(I(?:IntegrationEvent|Event|Message|Command)?Handler|IConsumer|IHandleMessages|IHandle|ICapSubscribe)\s*<\s*([\w.]+)\s*>`)
	csUsingRe      = regexp.MustCompile(`(?m)^\s*(?:global\s+)?using\s+(?:static\s+)?([A-Z][\w.]*)\s*;`)
	csPublishCall  = regexp.MustCompile(`^(?:Publish|Send|Enqueue|Schedule\w*|Request)(?:Async)?$`)
	csNewTypeRe    = regexp.MustCompile(`\bnew\s+([A-Z][\w.]*)\s*[({]`)
	csGenericArgRe = regexp.MustCompile(`<\s*([A-Z][\w.]*)\s*>\s*\(`)
	// Library buses: the namespace says which transport the repo configures.
	csBusLibs = []struct{ ns, broker string }{
		{"NServiceBus", ""}, {"Rebus", ""}, {"DotNetCore.CAP", ""}, {"Wolverine", ""}, // MassTransit: messaging.go
	}
	csTransportRe = regexp.MustCompile(`\b(?:Using|Use|Add)(RabbitMq|RabbitMQ|AzureServiceBus|ServiceBus|Kafka|AmazonSqs|Sqs|Nats)\w*\s*\(`)
	csPrimitive   = map[string]bool{"string": true, "object": true, "String": true, "Object": true, "T": true, "TEvent": true, "TMessage": true, "CancellationToken": true, "Guid": true}
)

var transportBroker = map[string]string{"rabbitmq": "rabbitmq", "azureservicebus": "servicebus", "servicebus": "servicebus", "kafka": "kafka", "amazonsqs": "sqs", "sqs": "sqs", "nats": "nats"}

// csModuleBrokers lists, per C# project of the repo, the brokers whose SDK
// one of its files imports (a «global using» counts for the project).
func (d *detector) csModuleBrokers() map[string][]string {
	out := map[string]map[string]bool{}
	for p, b := range d.in.Sources {
		if !strings.HasSuffix(p, ".cs") || symbols.IsTestPath(p) {
			continue
		}
		for _, m := range csUsingRe.FindAllSubmatch(b, -1) {
			if lib, ok := sdk.Lookup(string(m[1])); ok && lib.Cat == sdk.CatQueue && lib.Kind != "" {
				root := d.moduleRoot(p)
				if out[root] == nil {
					out[root] = map[string]bool{}
				}
				out[root][lib.Kind] = true
			}
		}
	}
	res := map[string][]string{}
	for root, ks := range out {
		for k := range ks {
			res[root] = append(res[root], k)
		}
		sort.Strings(res[root])
	}
	return res
}

func (d *detector) csEvents() {
	var files []string
	for p := range d.in.Sources {
		if strings.HasSuffix(p, ".cs") && !symbols.IsTestPath(p) && !d.generated(p) {
			files = append(files, p)
		}
	}
	if len(files) == 0 {
		return
	}
	sort.Strings(files)
	modBrokers := d.csModuleBrokers()
	// The transport a library bus is configured with, anywhere in the repo.
	libBroker := ""
	usesBusLib := false
	for _, p := range files {
		src := d.in.Sources[p]
		for _, m := range csUsingRe.FindAllSubmatch(src, -1) {
			for _, l := range csBusLibs {
				if string(m[1]) == l.ns || strings.HasPrefix(string(m[1]), l.ns+".") {
					usesBusLib = true
				}
			}
		}
		if m := csTransportRe.FindSubmatch(src); m != nil && libBroker == "" {
			libBroker = transportBroker[strings.ToLower(string(m[1]))]
		}
	}
	// The repo's own buses: the base type of what they publish.
	base := map[string]string{} // event base type -> broker
	for _, p := range files {
		bs := modBrokers[d.moduleRoot(p)]
		if len(bs) == 0 {
			continue
		}
		for _, m := range csPublishSigRe.FindAllSubmatch(d.in.Sources[p], -1) {
			t := lastSeg(string(m[1]))
			if csPrimitive[t] || len(d.classesNamed(t)) == 0 {
				continue
			}
			if _, ok := base[t]; !ok {
				base[t] = bs[0]
			}
		}
	}
	repoBroker := libBroker
	for _, b := range base {
		if repoBroker == "" {
			repoBroker = b
		}
	}
	// Event types: what derives from a bus's base type.
	events := map[string]string{} // type -> broker
	for round := 0; round < 3; round++ {
		for _, c := range d.in.Facts.Classes {
			if !strings.HasSuffix(c.Path, ".cs") || events[c.Name] != "" {
				continue
			}
			for _, b := range c.Bases {
				seg := lastSeg(b)
				if br, ok := base[seg]; ok {
					events[c.Name] = br
				} else if br, ok := events[seg]; ok && br != "" {
					events[c.Name] = br
				}
			}
		}
	}
	lineOf := func(src []byte, off int) int { return 1 + strings.Count(string(src[:off]), "\n") }
	handlerFunc := func(class string) (string, string) {
		for _, name := range []string{"handle", "handleasync", "consume", "consumeasync"} {
			for _, f := range d.byName[name] {
				if f.Class == class && !f.Test {
					return class + "." + f.Name, f.ID
				}
			}
		}
		return class, ""
	}
	// Consumers: explicit subscriptions, then handler classes nobody registers
	// by name (the library finds them by their interface).
	subscribed := map[string]bool{}
	for _, p := range files {
		src := d.in.Sources[p]
		for _, m := range csSubscribeRe.FindAllSubmatchIndex(src, -1) {
			ev, h := lastSeg(string(src[m[2]:m[3]])), lastSeg(string(src[m[4]:m[5]]))
			if len(d.classesNamed(h)) == 0 {
				continue // not a handler of the repo (AddScoped<IFoo, Foo> has another name anyway)
			}
			broker := events[ev]
			if broker == "" {
				broker = repoBroker
			}
			if broker == "" {
				continue
			}
			events[ev] = broker
			subscribed[h] = true
			name, fid := handlerFunc(h)
			d.addEntry(model.Entry{Kind: model.EntryConsumer, Topic: ev, Broker: broker, Handler: name, HandlerFunc: fid, Framework: "bus de eventos",
				Evidence: d.ev(p, lineOf(src, m[0]))})
		}
	}
	for _, p := range files {
		src := d.in.Sources[p]
		for _, m := range csHandlerOfRe.FindAllSubmatchIndex(src, -1) {
			class, iface, ev := string(src[m[2]:m[3]]), string(src[m[4]:m[5]]), lastSeg(string(src[m[6]:m[7]]))
			if subscribed[class] {
				continue
			}
			broker := events[ev]
			if broker == "" && (iface == "IHandleMessages" || iface == "ICapSubscribe") && usesBusLib {
				broker = libBroker
				if broker == "" {
					broker = "bus"
				}
			}
			if broker == "" {
				continue // an in-process handler (MediatR): not a message of a broker
			}
			events[ev] = broker
			name, fid := handlerFunc(class)
			d.addEntry(model.Entry{Kind: model.EntryConsumer, Topic: ev, Broker: broker, Handler: name, HandlerFunc: fid, Framework: "bus de eventos",
				Evidence: d.ev(p, lineOf(src, m[0]))})
		}
	}
	if len(events) == 0 && !usesBusLib {
		return
	}
	// Producers: where the code creates an event of the bus, and what it
	// hands to a library bus.
	for _, c := range d.in.Facts.Calls {
		if !strings.HasSuffix(c.Path, ".cs") || symbols.IsTestPath(c.Path) {
			continue
		}
		if f, ok := d.funcs[c.Func]; ok && f.Test {
			continue
		}
		if c.New {
			if br := events[lastSeg(c.Callee)]; br != "" && base[lastSeg(c.Callee)] == "" {
				d.addOut(model.Outbound{Kind: model.OutProduce, Topic: lastSeg(c.Callee), Broker: br, FromFunc: c.Func, Resolved: true, Evidence: d.ev(c.Path, c.Line)})
			}
			continue
		}
		if !usesBusLib || !csPublishCall.MatchString(c.Name) || len(base) > 0 {
			continue
		}
		// bus.Publish(new OrderSubmitted(…)), bus.Publish<OrderSubmitted>(…)
		t := ""
		for _, a := range c.Args {
			if m := csNewTypeRe.FindStringSubmatch(a.Value); m != nil {
				t = lastSeg(m[1])
				break
			}
		}
		if t == "" {
			if ln := snippet(d.in.Sources[c.Path], c.Line); ln != "" {
				if i := strings.Index(ln, c.Name); i >= 0 {
					if m := csGenericArgRe.FindStringSubmatch(ln[i:]); m != nil {
						t = lastSeg(m[1])
					}
				}
			}
		}
		if t == "" || csPrimitive[t] || len(d.classesNamed(t)) == 0 {
			continue
		}
		broker := libBroker
		if broker == "" {
			broker = "bus"
		}
		d.addOut(model.Outbound{Kind: model.OutProduce, Topic: t, Broker: broker, FromFunc: c.Func, Resolved: true, Evidence: d.ev(c.Path, c.Line)})
	}
}

// csBusFile reports whether a file is where the repo implements its own
// bus over a broker: its raw publish and consume calls are the mechanism,
// already drawn message by message.
func (d *detector) csBusFile(p string) bool {
	if d.busFiles == nil {
		d.busFiles = map[string]bool{}
		mb := d.csModuleBrokers()
		for f, b := range d.in.Sources {
			if strings.HasSuffix(f, ".cs") && len(mb[d.moduleRoot(f)]) > 0 {
				for _, m := range csPublishSigRe.FindAllSubmatch(b, -1) {
					if t := lastSeg(string(m[1])); !csPrimitive[t] && len(d.classesNamed(t)) > 0 {
						d.busFiles[f] = true
					}
				}
			}
		}
	}
	return d.busFiles[p]
}
