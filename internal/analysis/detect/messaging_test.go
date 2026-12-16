package detect

import (
	"sort"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func produced(r Result) []string {
	var out []string
	for _, o := range r.Outbounds {
		if o.Kind == model.OutProduce {
			out = append(out, o.Broker+" "+o.Topic)
		}
	}
	sort.Strings(out)
	return out
}

func consumed(r Result) []string {
	var out []string
	for _, e := range r.Entries {
		if e.Kind == model.EntryConsumer {
			out = append(out, e.Broker+" "+e.Topic+" -> "+e.Handler)
		}
	}
	sort.Strings(out)
	return out
}

func TestMessagingGatedByImports(t *testing.T) {
	r := runSrc(t, map[string]string{
		// No broker client imported: an in-process event bus, a mail sender.
		"src/events.ts": `import { EventEmitter } from 'events';
export function notify(bus: any, publisher: any, sender: any) {
  bus.publish('invoice.created', {});
  publisher.publish('x.y');
  sender.send('hello');
}
`,
		"app/notify.py": `import slack_sdk


def notify(client):
    client.send_message("general", "hi")
`,
		"src/kafka.ts": `import { Kafka } from 'kafkajs';
export async function emit(producer: any, consumer: any) {
  await producer.send({ topic: 'orders.created', messages: [] });
  await consumer.subscribe({ topic: 'orders.paid' });
}
`,
	})
	wantSet(t, produced(r), "kafka orders.created")
	wantSet(t, consumed(r), "kafka orders.paid -> emit")
}

func TestMessagingRabbitMQ(t *testing.T) {
	r := runSrc(t, map[string]string{
		"src/pub.js": `const amqp = require('amqplib');
async function emit(ch) {
  ch.sendToQueue('invoices.q', Buffer.from('x'));
  ch.publish('billing', 'payment.done', Buffer.from('x'));
  ch.publish('', 'direct.q', Buffer.from('x'));
}
`,
		"pub.go": `package main

import amqp "github.com/rabbitmq/amqp091-go"

func emit(ctx context.Context, ch *amqp.Channel) {
	ch.PublishWithContext(ctx, "events", "invoice.issued", false, false, amqp.Publishing{})
	msgs, _ := ch.Consume("work.q", "", true, false, false, false, nil)
	_ = msgs
}
`,
	})
	wantSet(t, produced(r), "rabbitmq invoices.q", "rabbitmq billing", "rabbitmq direct.q", "rabbitmq events")
	wantSet(t, consumed(r), "rabbitmq work.q -> emit")
}

func TestMessagingNATS(t *testing.T) {
	r := runSrc(t, map[string]string{
		"main.go": `package main

import "github.com/nats-io/nats.go"

const subj = "orders.created"

func run(nc *nats.Conn, js nats.JetStreamContext) {
	nc.Publish(subj, []byte("x"))
	js.PublishAsync("orders.audit", []byte("x"))
	nc.QueueSubscribe("orders.paid", "workers", onPaid)
}
`,
		"src/sub.ts": `import { connect } from 'nats';
export async function main() {
  const nc = await connect({ servers: 'nats://nats:4222' });
  nc.subscribe('users.created');
  nc.publish('users.welcome', sc.encode('x'));
}
`,
	})
	wantSet(t, produced(r), "nats orders.created", "nats orders.audit", "nats users.welcome")
	wantSet(t, consumed(r), "nats orders.paid -> run", "nats users.created -> main")
}

func TestMessagingRedis(t *testing.T) {
	r := runSrc(t, map[string]string{
		"app/events.py": `import redis

r = redis.Redis()


def emit():
    r.publish("invoices", "x")
    r.xadd("audit-stream", {"k": "v"})


def listen():
    p = r.pubsub()
    p.subscribe("payments")
`,
		"events.go": `package events

import "github.com/redis/go-redis/v9"

func emit(ctx context.Context, rdb *redis.Client) {
	rdb.Publish(ctx, "go-channel", "x")
	rdb.XAdd(ctx, &redis.XAddArgs{Stream: "go-stream", Values: map[string]any{}})
}
`,
	})
	wantSet(t, produced(r), "redis invoices", "redis audit-stream", "redis go-channel", "redis go-stream")
	wantSet(t, consumed(r), "redis payments -> listen")
}

func TestMessagingMassTransit(t *testing.T) {
	r := runSrc(t, map[string]string{
		"Publisher.cs": `using MassTransit;

public class Publisher
{
    public async Task Run(IPublishEndpoint bus)
    {
        await bus.Publish<InvoiceIssued>(new { Id = 1 });
        await bus.Publish(new PaymentCaptured { Id = 2 });
    }
}
`,
		"Consumers/InvoiceIssuedConsumer.cs": `using MassTransit;

public class InvoiceIssuedConsumer : IConsumer<Contracts.InvoiceIssued>
{
    public Task Consume(ConsumeContext<Contracts.InvoiceIssued> ctx) => Task.CompletedTask;
}
`,
	})
	wantSet(t, produced(r), "rabbitmq InvoiceIssued", "rabbitmq PaymentCaptured")
	wantSet(t, consumed(r), "rabbitmq InvoiceIssued -> Consume")
}

func TestMessagingCelery(t *testing.T) {
	r := runSrc(t, map[string]string{
		"app/tasks.py": `from celery import shared_task
from app.celery import app


@shared_task
def send_invoice(invoice_id):
    return invoice_id


@app.task(name="billing.recalculate")
def recalculate():
    return 1
`,
		"app/views.py": `from celery import current_app
from app.tasks import send_invoice, recalculate


def issue(invoice_id):
    send_invoice.delay(invoice_id)
    recalculate.apply_async(countdown=10)
    current_app.send_task("reports.build")
`,
		"app/other.py": `def unrelated(job):
    job.delay(5)
`,
	})
	wantSet(t, consumed(r), "celery send_invoice -> send_invoice", "celery billing.recalculate -> recalculate")
	wantSet(t, produced(r), "celery send_invoice", "celery billing.recalculate", "celery reports.build")
}

func TestMessagingBullMQ(t *testing.T) {
	r := runSrc(t, map[string]string{
		"src/queue.ts": `import { Queue, Worker } from 'bullmq';
const emails = new Queue('emails');
export async function enqueue() {
  await emails.add('welcome', { to: 'x' });
}
new Worker('emails', sendEmail);
`,
		"src/cart.ts": `export function add(cart: any) { cart.add('x'); }
`,
	})
	wantSet(t, produced(r), "bullmq emails")
	wantSet(t, consumed(r), "bullmq emails -> sendEmail")
}

func TestMessagingSQS(t *testing.T) {
	r := runSrc(t, map[string]string{
		"app/q.py": `import boto3

sqs = boto3.client("sqs")


def emit():
    sqs.send_message(QueueUrl="https://sqs/invoices", MessageBody="x")
`,
	})
	wantSet(t, produced(r), "sqs https://sqs/invoices")
}
