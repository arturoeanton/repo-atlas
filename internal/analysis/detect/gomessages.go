package detect

import (
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// In Go the topic of a Kafka message is rarely an argument of the call that
// sends it. It is a field of the message, or of the writer or reader the
// program builds once:
//
//	msg := sarama.ProducerMessage{Topic: kafka.Topic, Value: …}
//	producer.Input() <- &msg
//	w := &kafka.Writer{Addr: …, Topic: "orders"}
//	r := kafka.NewReader(kafka.ReaderConfig{Topic: "orders", GroupID: "billing"})
//
// The literal is where the code says the topic; its value is followed like
// any other (a constant, a package variable, an environment read with its
// default).

var (
	goKafkaImportRe = regexp.MustCompile(`"(github\.com/(?:IBM|Shopify)/sarama|github\.com/segmentio/kafka-go|github\.com/confluentinc/confluent-kafka-go(?:/v\d+)?/kafka|github\.com/twmb/franz-go/pkg/kgo)"`)
	goMsgLitRe      = regexp.MustCompile(`\b\w+\.(ProducerMessage|Message|Writer|WriterConfig|ReaderConfig|Record)\s*\{`)
	goTopicFieldRe  = regexp.MustCompile(`\bTopic\s*:\s*&?\s*("[^"\n]*"|[A-Za-z_][\w.]*)`)
)

func (d *detector) goMessages() {
	for p, b := range d.in.Sources {
		if !strings.HasSuffix(p, ".go") || symbols.IsTestPath(p) || d.generated(p) || !goKafkaImportRe.Match(b) {
			continue
		}
		src := string(b)
		for _, m := range goMsgLitRe.FindAllStringSubmatchIndex(src, -1) {
			body := src[m[1]:min(m[1]+600, len(src))]
			// the literal ends at its closing brace
			depth := 1
			for i := 0; i < len(body); i++ {
				if body[i] == '{' {
					depth++
				} else if body[i] == '}' {
					if depth--; depth == 0 {
						body = body[:i]
						break
					}
				}
			}
			t := goTopicFieldRe.FindStringSubmatchIndex(body)
			if t == nil {
				continue
			}
			expr := body[t[2]:t[3]]
			line := 1 + strings.Count(src[:m[1]+t[0]], "\n")
			fn := d.funcAt(p, line)
			topic := ""
			if strings.HasPrefix(expr, `"`) {
				topic = strings.Trim(expr, `"`)
			} else {
				topic = d.goValueName(model.Call{Path: p, Line: line, Func: fn}, expr)
				if topic == "" {
					if v, ok := d.res.Ident(expr, fn); ok {
						topic = v
					}
				}
			}
			if topic == "" || !storeNameRe.MatchString(topic) {
				continue
			}
			ev := d.ev(p, line)
			// The call that sends it may already say the topic.
			known := false
			for _, o := range d.out.Outbounds {
				if o.Kind == model.OutProduce && o.Topic == topic && o.Evidence.Path == p && (o.FromFunc == fn || o.Evidence.Line == line) {
					known = true
				}
			}
			for _, e := range d.out.Entries {
				if e.Kind == model.EntryConsumer && e.Topic == topic && e.Evidence.Path == p {
					known = known || src[m[2]:m[3]] == "ReaderConfig"
				}
			}
			if known {
				continue
			}
			if src[m[2]:m[3]] == "ReaderConfig" {
				d.addEntry(model.Entry{Kind: model.EntryConsumer, Topic: topic, Broker: "kafka", HandlerFunc: fn, Handler: d.funcs[fn].Name, Evidence: ev})
				continue
			}
			d.addOut(model.Outbound{Kind: model.OutProduce, Broker: "kafka", Topic: topic, FromFunc: fn, Resolved: true, Evidence: ev})
		}
	}
}

// funcAt returns the ID of the function that holds a line of a file.
func (d *detector) funcAt(p string, line int) string {
	best, size := "", 1<<30
	for _, f := range d.in.Facts.Functions {
		if f.Path == p && f.Start <= line && line <= f.End && f.End-f.Start < size {
			best, size = f.ID, f.End-f.Start
		}
	}
	return best
}
