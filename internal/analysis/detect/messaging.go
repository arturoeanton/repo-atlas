package detect

import (
	"github.com/arturoeanton/repo-atlas/internal/analysis/gotypes"
	"regexp"
	"slices"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Messaging detection gated by imports.
//
// Method names such as send/publish/subscribe are far too common to mean "a
// broker" on their own. A producer or consumer is only reported when the file
// imports a client of that broker (Facts.Imports plus require('x') calls), and
// the broker is taken from those imports.

var brokerImports = []struct {
	broker string
	re     *regexp.Regexp
}{
	{"kafka", regexp.MustCompile(`(?i)kafka|sarama|confluent`)},
	{"rabbitmq", regexp.MustCompile(`(?i)amqp|pika|rabbit`)},
	{"nats", regexp.MustCompile(`(?i)nats-io|^nats($|[./])|^@nats`)},
	{"redis", regexp.MustCompile(`(?i)redis`)},
	{"sqs", regexp.MustCompile(`(?i)sqs|^boto3|aiobotocore`)},
	{"sns", regexp.MustCompile(`(?i)(^|[^a-z])sns([^a-z]|$)|SimpleNotificationService`)},
	{"servicebus", regexp.MustCompile(`(?i)servicebus`)},
	{"jms", regexp.MustCompile(`(?i)(^|\.)jms(\.|$)`)},
	{"masstransit", regexp.MustCompile(`(?i)^masstransit`)},
	{"celery", regexp.MustCompile(`(?i)^celery`)},
	{"bullmq", regexp.MustCompile(`(?i)^bullmq$|^bull$`)},
}

// genericBrokers is the order in which a generic send/publish picks its broker.
var genericBrokers = []string{"kafka", "rabbitmq", "sqs", "sns", "servicebus", "nats", "jms"}

// brokersIn returns the brokers whose clients a file imports.
func (d *detector) brokersIn(path string) map[string]bool {
	if d.brokers == nil {
		d.brokers = map[string]map[string]bool{}
		add := func(p, mod string) {
			for _, b := range brokerImports {
				if b.re.MatchString(mod) {
					if d.brokers[p] == nil {
						d.brokers[p] = map[string]bool{}
					}
					d.brokers[p][b.broker] = true
				}
			}
		}
		for _, im := range d.in.Facts.Imports {
			add(im.Path, im.Module)
		}
		for _, c := range d.in.Facts.Calls {
			if (c.Callee == "require" || c.Callee == "import") && len(c.Args) > 0 && c.Args[0].Kind == "string" {
				add(c.Path, c.Args[0].Value)
			}
		}
	}
	return d.brokers[path]
}

// pickBroker chooses the broker of a generic producer/consumer: a hint in the
// receiver wins, then the imports.
func pickBroker(b map[string]bool, callee string) string {
	lc := strings.ToLower(callee)
	for _, k := range genericBrokers {
		if b[k] && strings.Contains(lc, k) {
			return k
		}
	}
	for _, k := range genericBrokers {
		if b[k] {
			return k
		}
	}
	return ""
}

// strArgs returns the resolved string arguments of a call (contexts,
// buffers and objects are skipped).
func (d *detector) strArgs(c model.Call) []string {
	var out []string
	for _, a := range c.Args {
		if a.Key != "" || (a.Kind != "string" && a.Kind != "ident" && a.Kind != "template") {
			continue
		}
		v, ok := d.res.Arg(a, c.Func)
		if a.Kind == "ident" && !ok {
			continue
		}
		out = append(out, v)
	}
	return out
}

var (
	natsPub       = map[string]bool{"Publish": true, "PublishAsync": true, "PublishMsg": true, "publish": true}
	natsSub       = map[string]bool{"Subscribe": true, "QueueSubscribe": true, "ChanSubscribe": true, "SubscribeSync": true, "QueueSubscribeSync": true, "subscribe": true}
	redisStreamRe = regexp.MustCompile(`\bStreams?\s*:\s*(?:\[\]string\{)?\s*"([^"]+)"`)
	newTypeRe     = regexp.MustCompile(`^new\s+([\w.]+)`)
	genericTypeRe = regexp.MustCompile(`\b(?:Publish|Send)\s*<\s*([\w.]+)\s*>`)
	consumerOfRe  = regexp.MustCompile(`IConsumer\s*<\s*([\w.]+)\s*>`)
)

// messagingOut detects producers. It reports whether c was one.
func (d *detector) messagingOut(c model.Call, recv string, ev model.Evidence) bool {
	b := d.brokersIn(c.Path)
	produce := func(broker string, topics ...string) bool {
		n := 0
		for _, t := range topics {
			if t == "" || strings.Contains(t, " ") {
				continue
			}
			d.addOut(model.Outbound{Kind: model.OutProduce, Topic: t, Broker: broker, FromFunc: c.Func, Resolved: true, Evidence: ev})
			n++
		}
		if n == 0 && broker != "" {
			if ts := d.goNamed(c); len(ts) > 0 {
				for _, t := range ts {
					d.addOut(model.Outbound{Kind: model.OutProduce, Topic: t, Broker: broker, FromFunc: c.Func, Resolved: true, Evidence: ev})
				}
				return true
			}
			// The call publishes, but the topic's name comes from
			// configuration or a variable: the edge to the broker is still a
			// fact of the code. Topic "" = not named in the code.
			d.addOut(model.Outbound{Kind: model.OutProduce, Broker: broker, FromFunc: c.Func, Evidence: ev})
			return true
		}
		return n > 0
	}
	first := func() string {
		if s := d.strArgs(c); len(s) > 0 {
			return s[0]
		}
		return ""
	}
	isGo, isJS, isCS := strings.HasSuffix(c.Path, ".go"), isJSPath(c.Path), strings.HasSuffix(c.Path, ".cs")
	switch {
	// Celery: task.delay(...) / task.apply_async(...) / app.send_task("name")
	case (c.Name == "delay" || c.Name == "apply_async") && d.celery[recv] != "":
		return produce("celery", d.celery[recv])
	case c.Name == "send_task" && b["celery"]:
		return produce("celery", first())
	// BullMQ: queue.add('job', data) on a `new Queue('q')`
	case c.Name == "add" && b["bullmq"] && d.bullQ[c.Path+"|"+recv] != "":
		return produce("bullmq", d.bullQ[c.Path+"|"+recv])
	// MassTransit: bus.Publish<T>(...) / Publish(new T { ... }) / Send<T>
	case isCS && b["masstransit"] && (c.Name == "Publish" || c.Name == "Send" || c.Name == "PublishAsync"):
		if m := genericTypeRe.FindStringSubmatch(snippet(d.in.Sources[c.Path], c.Line)); m != nil {
			return produce(d.massTransitBroker(), lastSeg(m[1]))
		}
		for _, a := range c.Args {
			if m := newTypeRe.FindStringSubmatch(a.Value); m != nil {
				return produce(d.massTransitBroker(), lastSeg(m[1]))
			}
		}
		return false
	// NATS: nc.Publish("subject", data), js.Publish / js.PublishAsync
	case b["nats"] && natsPub[c.Name] && !b["kafka"]:
		return produce("nats", first())
	// Redis pub/sub and streams
	case b["redis"] && strings.EqualFold(c.Name, "publish") && !b["kafka"] && !b["nats"]:
		return produce("redis", first())
	case b["redis"] && strings.EqualFold(c.Name, "xadd"):
		for _, a := range c.Args {
			if a.Kind == "object" || a.Kind == "other" {
				if m := redisStreamRe.FindStringSubmatch(a.Value); m != nil {
					return produce("redis", m[1])
				}
			}
		}
		return produce("redis", first())
	// RabbitMQ: amqplib ch.sendToQueue('q') / ch.publish('ex', 'key'); amqp091 ch.Publish(ex, key, ...)
	case b["rabbitmq"] && c.Name == "sendToQueue":
		return produce("rabbitmq", first())
	case b["rabbitmq"] && (isJS && c.Name == "publish" || isGo && (c.Name == "Publish" || c.Name == "PublishWithContext")):
		s := d.strArgs(c)
		switch {
		case len(s) >= 2 && s[0] == "":
			return produce("rabbitmq", s[1])
		case len(s) >= 1:
			return produce("rabbitmq", s[0])
		}
		return false
	// Generic producers (Kafka clients, Spring KafkaTemplate...), gated by imports.
	case (c.Name == "send" || c.Name == "sendDefault" || c.Name == "produce" || c.Name == "Produce" || c.Name == "ProduceAsync" ||
		c.Name == "WriteMessages" || c.Name == "publish" || c.Name == "Publish" || c.Name == "send_and_wait") && producerRe.MatchString(c.Callee):
		broker := pickBroker(b, c.Callee)
		if broker == "" {
			return false
		}
		return produce(broker, d.topics(c)...)
	case c.Name == "convertAndSend" || c.Name == "basic_publish" || c.Name == "BasicPublish":
		broker := "rabbitmq"
		if b["jms"] && !b["rabbitmq"] {
			broker = "jms"
		}
		return produce(broker, d.topics(c)...)
	case c.Name == "send_message" || c.Name == "SendMessageAsync":
		broker := ""
		switch {
		case b["servicebus"]:
			broker = "servicebus"
		case b["sqs"] || strings.Contains(strings.ToLower(recv), "sqs"):
			broker = "sqs"
		}
		if broker == "" {
			return false
		}
		return produce(broker, d.topics(c)...)
	}
	return false
}

// massTransitBroker is the transport configured for MassTransit.
func (d *detector) massTransitBroker() string {
	for _, dep := range d.in.Config.Dependencies {
		n := strings.ToLower(dep.Name)
		switch {
		case strings.Contains(n, "masstransit.amazonsqs"):
			return "sqs"
		case strings.Contains(n, "masstransit.azure.servicebus"):
			return "servicebus"
		case strings.Contains(n, "masstransit.kafka"):
			return "kafka"
		}
	}
	return "rabbitmq"
}

// messagingEntry detects the consumers that need imports or classes:
// NATS/Redis subscriptions, BullMQ workers and MassTransit consumers. It
// reports whether c was one.
func (d *detector) messagingEntry(c model.Call, recv string, ev model.Evidence) bool {
	b := d.brokersIn(c.Path)
	consume := func(broker string, topics ...string) bool {
		n := 0
		for _, t := range topics {
			if t == "" || strings.Contains(t, " ") {
				continue
			}
			h, hf := d.consumerHandler(c)
			d.addEntry(model.Entry{Kind: model.EntryConsumer, Topic: t, Broker: broker, Handler: h, HandlerFunc: hf, Evidence: ev})
			n++
		}
		if n == 0 && broker != "" {
			if ts := d.goNamed(c); len(ts) > 0 {
				// Kept aside: when the caller that names the queue is itself
				// an entry («rmq.Consume(ctx, "wa.incoming", h)»), this
				// wrapper is not a second consumer.
				h, hf := d.consumerHandler(c)
				for _, t := range ts {
					d.namedConsumers = append(d.namedConsumers, model.Entry{Kind: model.EntryConsumer, Topic: t, Broker: broker, Handler: h, HandlerFunc: hf, Evidence: ev})
				}
				return true
			}
		}
		return n > 0
	}
	switch {
	case c.New && c.Name == "Queue" && b["bullmq"] && c.Assign != "":
		if s := d.strArgs(c); len(s) > 0 {
			d.bullQ[c.Path+"|"+c.Assign] = s[0]
		}
		return true
	case c.New && c.Name == "Worker" && b["bullmq"]:
		s := d.strArgs(c)
		if len(s) == 0 {
			return false
		}
		e := model.Entry{Kind: model.EntryConsumer, Topic: s[0], Broker: "bullmq", Evidence: ev}
		if len(c.Args) > 1 && c.Args[1].Kind == "ident" {
			e.Handler = lastSeg(c.Args[1].Value)
		} else {
			e.Handler, e.HandlerFunc = d.funcName(c.Func), c.Func
		}
		d.addEntry(e)
		return true
	case b["nats"] && natsSub[c.Name] && !b["kafka"]:
		s := d.strArgs(c)
		if len(s) == 0 {
			return false
		}
		return consume("nats", s[0])
	case b["redis"] && (strings.EqualFold(c.Name, "subscribe") || strings.EqualFold(c.Name, "psubscribe")) && !b["kafka"] && !b["nats"]:
		return consume("redis", d.strArgs(c)...)
	case b["redis"] && strings.EqualFold(c.Name, "XReadGroup"):
		for _, a := range c.Args {
			if m := redisStreamRe.FindStringSubmatch(a.Value); m != nil {
				return consume("redis", m[1])
			}
		}
	case b["rabbitmq"] && c.Name == "Consume" && strings.HasSuffix(c.Path, ".go"):
		s := d.strArgs(c)
		if len(s) == 0 {
			return false
		}
		return consume("rabbitmq", s[0])
	}
	return false
}

// massTransitConsumers turns classes implementing IConsumer<T> into consumer
// entries of message T.
func (d *detector) massTransitConsumers() {
	for _, cl := range d.in.Facts.Classes {
		if !d.brokersIn(cl.Path)["masstransit"] {
			continue
		}
		is := false
		for _, b := range cl.Bases {
			if lastSeg(b) == "IConsumer" {
				is = true
			}
		}
		if !is {
			continue
		}
		lines := strings.Split(string(d.in.Sources[cl.Path]), "\n")
		end := min(len(lines), cl.Line+3)
		if cl.Line < 1 || cl.Line > len(lines) {
			continue
		}
		for _, m := range consumerOfRe.FindAllStringSubmatch(strings.Join(lines[cl.Line-1:end], "\n"), -1) {
			d.addEntry(model.Entry{Kind: model.EntryConsumer, Topic: lastSeg(m[1]), Broker: d.massTransitBroker(), Handler: "Consume",
				HandlerFunc: d.findFunc("Consume", cl.Path, cl.Name), Framework: "MassTransit", Evidence: d.ev(cl.Path, cl.Line)})
		}
	}
}

// celeryEntry records a Celery task (@shared_task, @app.task) as a consumer.
func (d *detector) celeryEntry(a model.Annotation) bool {
	name := a.Name
	isTask := name == "shared_task" || name == "celery.shared_task" || strings.HasSuffix(name, ".task") && strings.Count(name, ".") == 1
	if !isTask {
		return false
	}
	if !d.brokersIn(a.Path)["celery"] || a.Target == "" {
		return false
	}
	task := a.Target
	for _, x := range a.Args {
		if x.Key == "name" {
			if v, ok := d.res.Arg(x, a.TargetFunc); ok && v != "" {
				task = v
			}
		}
	}
	d.celery[a.Target] = task
	d.addEntry(model.Entry{Kind: model.EntryConsumer, Topic: task, Broker: "celery", Handler: a.Target, HandlerFunc: a.TargetFunc, Framework: "Celery", Evidence: d.ev(a.Path, a.Line)})
	return true
}

// consumerHandler is the function that handles the messages of a
// subscription: the one passed to it («rmq.Consume(ctx, "q",
// svc.HandleIncoming)», «nc.Subscribe("s", onOrder)»), resolved through the
// declared types in Go. When the call takes no function of the repo (a
// reader polled in a loop), the handler is the function that subscribes.
func (d *detector) consumerHandler(c model.Call) (name, funcID string) {
	for i := len(c.Args) - 1; i >= 0; i-- {
		a := c.Args[i]
		if a.Kind != "ident" || !identRe.MatchString(a.Value) {
			continue
		}
		if strings.HasSuffix(c.Path, ".go") && strings.Contains(a.Value, ".") {
			if id := d.goHandlerFunc(c, a); id != "" {
				return d.funcs[id].Name, id
			}
			continue
		}
		n := lastSeg(a.Value)
		if fs := d.byName[strings.ToLower(n)]; len(fs) > 0 {
			if id := d.findFunc(n, c.Path, ""); id != "" {
				return n, id
			}
		}
	}
	hf := d.consumeLoop(c)
	return d.funcName(hf), hf
}

var topicNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{1,120}$`)

// goNamed lists the topics or queues a Go call names through a value that
// is not a literal at the call: a parameter («Publish(ctx, queue, data)»
// called with "wa.outgoing"), a field, a constant of another package, or a
// variable of the environment with the value the repo's configuration (or
// the code's default) gives it.
func (d *detector) goNamed(c model.Call) []string {
	if !strings.HasSuffix(c.Path, ".go") {
		return nil
	}
	if d.gt == nil {
		d.gt = gotypes.Build(d.in.Sources)
	}
	fn := d.funcs[c.Func]
	for _, a := range c.Args {
		if a.Key != "" || a.Kind != "ident" && a.Kind != "other" || !identRe.MatchString(a.Value) {
			continue
		}
		var names []string
		for _, v := range d.gt.Values(c.Path, fn.Name, fn.Class, a.Value) {
			t := v.Lit
			if v.Env != "" {
				if cv := strings.Trim(strings.TrimSpace(d.in.Config.Env[v.Env]), `"'`); cv != "" {
					t = cv
				}
				t += v.Suffix
			}
			if !topicNameRe.MatchString(t) || strings.Contains(t, "://") || slices.Contains(names, t) {
				continue
			}
			if names = append(names, t); len(names) >= 8 {
				break
			}
		}
		if len(names) > 0 {
			return names
		}
	}
	return nil
}

// flushNamedConsumers adds the consumers named through a parameter or the
// configuration that no other entry already covers.
func (d *detector) flushNamedConsumers() {
	have := map[string]bool{}
	for _, e := range d.out.Entries {
		if e.Kind == model.EntryConsumer {
			have[e.Broker+"|"+e.Topic] = true
		}
	}
	for _, e := range d.namedConsumers {
		if !have[e.Broker+"|"+e.Topic] {
			have[e.Broker+"|"+e.Topic] = true
			d.addEntry(e)
		}
	}
	d.namedConsumers = nil
}
