package detect

import (
	"fmt"
	"sort"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func outs(r Result) []string {
	var out []string
	for _, o := range r.Outbounds {
		switch o.Kind {
		case model.OutDB:
			out = append(out, fmt.Sprintf("db %s %s", o.DB, o.Method))
		case model.OutHTTP:
			if o.System != "" {
				out = append(out, fmt.Sprintf("api %s %s", o.System, o.Op))
			} else {
				out = append(out, fmt.Sprintf("http %s %s %s", o.Method, o.Host, o.Route))
			}
		case model.OutProduce:
			out = append(out, fmt.Sprintf("produce %s %q", o.Broker, o.Topic))
		}
	}
	sort.Strings(out)
	return out
}

// The type the code declares says what a call reaches: an S3 client, a
// Redis client, a MongoDB collection. The variable's name decides nothing.
func TestGoSDKByDeclaredType(t *testing.T) {
	r := runSrc(t, map[string]string{
		"internal/store/store.go": `package store

import (
	"context"
	"net/smtp"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type Files struct{ thing *s3.Client }

var Mails *mongo.Collection

func New() *redis.Client { return redis.NewClient(&redis.Options{}) }

func (f *Files) Save(ctx context.Context) {
	f.thing.PutObject(ctx, &s3.PutObjectInput{})
	opts := options.Find()
	opts.SetLimit(10)
	Mails.Find(ctx, nil, opts)
	x := New()
	x.Get(ctx, "k").Result()
	smtp.SendMail("h:25", nil, "a", nil, nil)
	f.helper()
}

func (f *Files) helper() {}
`,
	})
	wantSet(t, outs(r), "db s3 PutObject", "db mongodb Find", "db redis connect", "db redis Get", "api smtp SendMail")
}

// The engine is the one the code opens, and the host of an HTTP call is the
// value the code gives to its base URL.
func TestGoEngineAndBaseURL(t *testing.T) {
	r := runSrc(t, map[string]string{
		"internal/pay/client.go": `package pay

import (
	"context"
	"database/sql"
	"net/http"

	_ "github.com/sijms/go-ora/v2"
)

const baseURL = "https://api.mercadopago.com"

type Client struct {
	apiURL string
	db     *sql.DB
}

func New() *Client {
	db, _ := sql.Open("oracle", "dsn")
	return &Client{apiURL: baseURL, db: db}
}

func (c *Client) Charge(ctx context.Context) {
	req, _ := http.NewRequestWithContext(ctx, "POST", c.apiURL+"/preapproval", nil)
	http.DefaultClient.Do(req)
	c.db.QueryContext(ctx, "SELECT id FROM payments WHERE id = :1", 1)
}
`,
	})
	wantSet(t, outs(r), "db oracle connect", "db oracle QueryContext", "http POST api.mercadopago.com /preapproval")
}

// A handler built by a factory, and the function a subscription delivers to.
func TestGoHandlerFactoryAndConsumerHandler(t *testing.T) {
	r := runSrc(t, map[string]string{
		"api/generic.go": `package api

import "github.com/gofiber/fiber/v2"

func GetElements[T any](name string) func(c *fiber.Ctx) error {
	return func(c *fiber.Ctx) error { return nil }
}
`,
		"cmd/main.go": `package main

import (
	"example.com/app/api"
	"github.com/gofiber/fiber/v2"
	amqp "github.com/rabbitmq/amqp091-go"
)

type Bot struct{}

func (b *Bot) HandleIncoming(d []byte) error { return nil }

type Queue struct{ ch *amqp.Channel }

func (q *Queue) Consume(name string, h func([]byte) error) {}

func main() {
	app := fiber.New()
	app.Get("/templates", api.GetElements[Template]("templates"))
	bot := &Bot{}
	q := &Queue{}
	q.Consume("wa.incoming", bot.HandleIncoming)
}
`,
	})
	got := map[string]string{}
	for _, e := range r.Entries {
		got[e.Kind+" "+e.Route+e.Topic] = e.Handler
	}
	if got["http /templates"] != "GetElements" {
		t.Errorf("factory handler: %v", got)
	}
	if got["consumer wa.incoming"] != "HandleIncoming" {
		t.Errorf("consumer handler: %v", got)
	}
}

func TestCSLib(t *testing.T) {
	cases := []struct {
		full, recv string
		usings     []string
		kind       string
	}{
		{"ServiceBusSender", "ServiceBusSender", []string{"Azure.Messaging.ServiceBus", "Siigo.Library.Contracts"}, "servicebus"},
		{"TemporalClient", "TemporalClient", []string{"Temporalio.Client"}, "temporal"},
		{"IDatabase", "IDatabase", []string{"StackExchange.Redis"}, "redis"},
		{"System.Net.Mail.SmtpClient", "SmtpClient", nil, "smtp"},
		// resolved from the package's assembly: the namespace decides alone
		{"Azure.Messaging.ServiceBus.ServiceBusSender", "ServiceBusSender", nil, "servicebus"},
		{"Temporalio.Workflows.Workflow", "Workflow", nil, "temporal"},
		{"Polly.Retry.RetryPolicy", "RetryPolicy", []string{"StackExchange.Redis"}, ""},
		// a package type next to an SDK's using is not that SDK's
		{"IRepositoryClient", "IRepositoryClient", []string{"Azure.Messaging.ServiceBus", "Siigo.Library.Contracts"}, ""},
	}
	for _, c := range cases {
		l, ok := csLib(c.full, c.recv, c.usings)
		if (c.kind == "") == ok || l.Kind != c.kind {
			t.Errorf("%s: got %+v %v", c.recv, l, ok)
		}
	}
}
