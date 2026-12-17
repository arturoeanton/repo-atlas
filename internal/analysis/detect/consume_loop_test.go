package detect

import (
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// The handler of a subscription is the function that takes the messages,
// not the constructor that subscribes.
func TestConsumerHandlerIsTheConsumeLoop(t *testing.T) {
	r := runSrc(t, map[string]string{"Consumer.cs": `using Confluent.Kafka;
public class Consumer : BackgroundService {
    private const string TopicName = "orders";
    private readonly IConsumer<string, byte[]> _consumer;
    public Consumer(ILogger<Consumer> logger) {
        _consumer = BuildConsumer("kafka:9092");
        _consumer.Subscribe(TopicName);
    }
    protected override async Task ExecuteAsync(CancellationToken ct) {
        while (!ct.IsCancellationRequested) {
            var result = _consumer.Consume(ct);
            ProcessMessage(result.Message);
        }
    }
    private void ProcessMessage(Message<string, byte[]> message) { }
}`})
	found := false
	for _, e := range r.Entries {
		if e.Kind != model.EntryConsumer {
			continue
		}
		found = true
		if e.Topic != "orders" || !strings.Contains(e.HandlerFunc, "ExecuteAsync") {
			t.Errorf("consumer %q handled by %q (%s)", e.Topic, e.Handler, e.HandlerFunc)
		}
	}
	if !found {
		t.Fatalf("no consumer entry: %+v", r.Entries)
	}
	// Subscribing and consuming in one function keeps that function.
	r = runSrc(t, map[string]string{"worker.py": `from confluent_kafka import Consumer

def run():
    consumer = Consumer({"group.id": "g"})
    consumer.subscribe(["payments"])
    while True:
        msg = consumer.poll(1.0)
        handle(msg)

def handle(msg):
    pass
`})
	for _, e := range r.Entries {
		if e.Kind == model.EntryConsumer && !strings.Contains(e.HandlerFunc, "run") {
			t.Errorf("consumer handled by %q", e.HandlerFunc)
		}
	}
}
