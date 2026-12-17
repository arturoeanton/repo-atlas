// Package sdk is the catalog of client libraries that talk to something
// outside the process: database drivers, caches, brokers, object storage,
// search engines and third-party APIs. Detection asks it one question: «the
// code calls a value whose type comes from this package: what is on the
// other side?». The answer comes from the import the code declares, never
// from how a variable is named.
package sdk

import (
	"sort"
	"strings"
)

// Categories.
const (
	CatSQL     = "sql"     // relational database
	CatDoc     = "doc"     // document / wide-column database
	CatKV      = "kv"      // key-value store or cache
	CatSearch  = "search"  // search engine
	CatStorage = "storage" // object storage
	CatQueue   = "queue"   // broker
	CatMail    = "mail"    // mail delivery
	CatAPI     = "api"     // a third party's API through its SDK
)

// Lib is what a client library talks to.
type Lib struct {
	Kind string // postgres, redis, s3, kafka, stripe… ("" for a generic SQL layer: database/sql, GORM)
	Cat  string
	Host string // CatAPI and hosted services: the public host of the API
}

// Store reports whether the library is a place where data lives (a node the
// «Datos» views draw): databases, caches, search engines, object storage.
func (l Lib) Store() bool {
	switch l.Cat {
	case CatSQL, CatDoc, CatKV, CatSearch, CatStorage:
		return true
	}
	return false
}

type entry struct {
	prefix string
	Lib
}

func group(cat, kind, host string, prefixes ...string) []entry {
	out := make([]entry, len(prefixes))
	for i, p := range prefixes {
		out[i] = entry{p, Lib{Kind: kind, Cat: cat, Host: host}}
	}
	return out
}

var catalog = func() []entry {
	var c []entry
	add := func(es []entry) { c = append(c, es...) }
	// ── Relational ─────────────────────────────────────────────────────
	add(group(CatSQL, "postgres", "",
		"github.com/lib/pq", "github.com/jackc/pgx", "github.com/jackc/pgconn", "github.com/go-pg/pg", "gorm.io/driver/postgres",
		"pg", "pg-promise", "postgres", "@neondatabase/serverless", "psycopg", "psycopg2", "asyncpg", "pg8000",
		"Npgsql", "org.postgresql", "io.r2dbc.postgresql"))
	add(group(CatSQL, "mysql", "",
		"github.com/go-sql-driver/mysql", "gorm.io/driver/mysql", "mysql", "mysql2", "pymysql", "MySQLdb", "mysql.connector", "aiomysql",
		"MySql.Data", "MySqlConnector", "Pomelo.EntityFrameworkCore.MySql", "com.mysql"))
	add(group(CatSQL, "mariadb", "", "mariadb", "org.mariadb.jdbc"))
	add(group(CatSQL, "sqlserver", "",
		"github.com/microsoft/go-mssqldb", "github.com/denisenkom/go-mssqldb", "gorm.io/driver/sqlserver", "mssql", "tedious",
		"pyodbc", "pymssql", "Microsoft.Data.SqlClient", "System.Data.SqlClient", "Microsoft.EntityFrameworkCore.SqlServer", "com.microsoft.sqlserver"))
	add(group(CatSQL, "oracle", "",
		"github.com/godror/godror", "github.com/sijms/go-ora", "github.com/mattn/go-oci8", "oracledb", "cx_Oracle",
		"Oracle.ManagedDataAccess", "Oracle.EntityFrameworkCore", "oracle.jdbc", "com.oracle.database"))
	add(group(CatSQL, "sqlite", "",
		"modernc.org/sqlite", "github.com/mattn/go-sqlite3", "github.com/glebarez/sqlite", "github.com/glebarez/go-sqlite", "gorm.io/driver/sqlite",
		"sqlite3", "better-sqlite3", "aiosqlite", "Microsoft.Data.Sqlite", "System.Data.SQLite", "org.sqlite"))
	add(group(CatSQL, "clickhouse", "", "github.com/ClickHouse/clickhouse-go", "@clickhouse/client", "clickhouse_driver", "clickhouse_connect", "ClickHouse.Client"))
	// SQL layers: the engine is the driver's.
	add(group(CatSQL, "", "",
		"database/sql", "github.com/jmoiron/sqlx", "gorm.io/gorm", "github.com/uptrace/bun", "entgo.io/ent", "xorm.io/xorm",
		"github.com/Masterminds/squirrel", "github.com/doug-martin/goqu",
		"sequelize", "typeorm", "knex", "@prisma/client", "drizzle-orm", "sqlalchemy", "peewee", "tortoise",
		"Dapper", "Microsoft.EntityFrameworkCore", "System.Data.Common", "System.Data",
		"java.sql", "javax.sql", "javax.persistence", "jakarta.persistence", "org.springframework.jdbc", "org.springframework.data.jpa", "org.hibernate", "org.jooq", "org.mybatis"))
	// ── Document / wide-column ─────────────────────────────────────────
	add(group(CatDoc, "mongodb", "",
		"go.mongodb.org/mongo-driver", "gopkg.in/mgo.v2", "github.com/globalsign/mgo", "mongodb", "mongoose", "pymongo", "motor", "mongoengine",
		"MongoDB.Driver", "MongoDB.Bson", "com.mongodb", "org.springframework.data.mongodb"))
	add(group(CatDoc, "couchbase", "", "github.com/couchbase/gocb", "couchbase", "Couchbase", "com.couchbase"))
	add(group(CatDoc, "cassandra", "", "github.com/gocql/gocql", "cassandra-driver", "cassandra", "Cassandra", "com.datastax"))
	add(group(CatDoc, "dynamodb", "",
		"github.com/aws/aws-sdk-go-v2/service/dynamodb", "github.com/aws/aws-sdk-go/service/dynamodb", "github.com/guregu/dynamo",
		"@aws-sdk/client-dynamodb", "@aws-sdk/lib-dynamodb", "Amazon.DynamoDBv2", "software.amazon.awssdk.services.dynamodb"))
	add(group(CatDoc, "firestore", "", "cloud.google.com/go/firestore", "@google-cloud/firestore", "google.cloud.firestore", "Google.Cloud.Firestore"))
	add(group(CatDoc, "cosmosdb", "", "github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos", "@azure/cosmos", "azure.cosmos", "Microsoft.Azure.Cosmos"))
	// ── Key-value / cache ──────────────────────────────────────────────
	add(group(CatKV, "redis", "",
		"github.com/redis/go-redis", "github.com/go-redis/redis", "github.com/gomodule/redigo", "github.com/redis/rueidis",
		"redis", "ioredis", "@redis/client", "aioredis", "StackExchange.Redis", "Microsoft.Extensions.Caching.StackExchangeRedis",
		"redis.clients.jedis", "io.lettuce", "org.springframework.data.redis", "org.redisson"))
	add(group(CatKV, "memcached", "", "github.com/bradfitz/gomemcache", "memcached", "memjs", "pymemcache", "Enyim.Caching"))
	add(group(CatKV, "etcd", "", "go.etcd.io/etcd"))
	add(group(CatKV, "bolt", "", "go.etcd.io/bbolt", "github.com/boltdb/bolt"))
	add(group(CatKV, "badger", "", "github.com/dgraph-io/badger"))
	// ── Search ─────────────────────────────────────────────────────────
	add(group(CatSearch, "elasticsearch", "",
		"github.com/elastic/go-elasticsearch", "github.com/olivere/elastic", "@elastic/elasticsearch", "elasticsearch",
		"Elastic.Clients.Elasticsearch", "Nest", "org.elasticsearch", "co.elastic.clients"))
	add(group(CatSearch, "opensearch", "", "github.com/opensearch-project/opensearch-go", "@opensearch-project/opensearch", "opensearchpy", "OpenSearch.Client", "org.opensearch"))
	// ── Object storage ─────────────────────────────────────────────────
	add(group(CatStorage, "s3", "",
		"github.com/aws/aws-sdk-go-v2/service/s3", "github.com/aws/aws-sdk-go-v2/feature/s3", "github.com/aws/aws-sdk-go/service/s3",
		"github.com/minio/minio-go", "@aws-sdk/client-s3", "@aws-sdk/lib-storage", "minio", "Amazon.S3", "Minio", "software.amazon.awssdk.services.s3", "io.minio"))
	add(group(CatStorage, "gcs", "", "cloud.google.com/go/storage", "@google-cloud/storage", "google.cloud.storage", "Google.Cloud.Storage"))
	add(group(CatStorage, "azureblob", "", "github.com/Azure/azure-sdk-for-go/sdk/storage/azblob", "@azure/storage-blob", "azure.storage.blob", "Azure.Storage.Blobs", "com.azure.storage.blob"))
	// ── Brokers ────────────────────────────────────────────────────────
	add(group(CatQueue, "kafka", "",
		"github.com/segmentio/kafka-go", "github.com/IBM/sarama", "github.com/Shopify/sarama", "github.com/confluentinc/confluent-kafka-go", "github.com/twmb/franz-go",
		"kafkajs", "node-rdkafka", "kafka", "aiokafka", "confluent_kafka", "Confluent.Kafka", "org.apache.kafka", "org.springframework.kafka"))
	add(group(CatQueue, "rabbitmq", "",
		"github.com/rabbitmq/amqp091-go", "github.com/streadway/amqp", "amqplib", "amqp-connection-manager", "pika", "aio_pika", "RabbitMQ.Client", "com.rabbitmq", "org.springframework.amqp"))
	add(group(CatQueue, "nats", "", "github.com/nats-io/nats.go", "nats", "NATS.Client", "io.nats"))
	add(group(CatQueue, "sqs", "", "github.com/aws/aws-sdk-go-v2/service/sqs", "github.com/aws/aws-sdk-go/service/sqs", "@aws-sdk/client-sqs", "Amazon.SQS", "software.amazon.awssdk.services.sqs"))
	add(group(CatQueue, "sns", "", "github.com/aws/aws-sdk-go-v2/service/sns", "github.com/aws/aws-sdk-go/service/sns", "@aws-sdk/client-sns", "Amazon.SimpleNotificationService", "software.amazon.awssdk.services.sns"))
	add(group(CatQueue, "pubsub", "", "cloud.google.com/go/pubsub", "@google-cloud/pubsub", "google.cloud.pubsub", "Google.Cloud.PubSub"))
	add(group(CatQueue, "servicebus", "", "github.com/Azure/azure-sdk-for-go/sdk/messaging/azservicebus", "@azure/service-bus", "azure.servicebus", "Azure.Messaging.ServiceBus"))
	add(group(CatQueue, "mqtt", "", "github.com/eclipse/paho.mqtt.golang", "mqtt", "paho", "MQTTnet"))
	// ── Mail ───────────────────────────────────────────────────────────
	add(group(CatMail, "smtp", "", "net/smtp", "gopkg.in/gomail.v2", "github.com/go-mail/mail", "github.com/wneessen/go-mail", "github.com/jordan-wright/email",
		"nodemailer", "smtplib", "MailKit", "System.Net.Mail", "javax.mail", "jakarta.mail", "org.springframework.mail"))
	add(group(CatMail, "ses", "email.amazonaws.com", "github.com/aws/aws-sdk-go-v2/service/ses", "github.com/aws/aws-sdk-go-v2/service/sesv2", "github.com/aws/aws-sdk-go/service/ses", "@aws-sdk/client-ses", "@aws-sdk/client-sesv2", "Amazon.SimpleEmail"))
	add(group(CatMail, "sendgrid", "api.sendgrid.com", "github.com/sendgrid/sendgrid-go", "@sendgrid/mail", "sendgrid", "SendGrid"))
	add(group(CatMail, "mailgun", "api.mailgun.net", "github.com/mailgun/mailgun-go", "mailgun.js", "mailgun-js"))
	add(group(CatMail, "resend", "api.resend.com", "github.com/resend/resend-go", "resend"))
	// ── Third-party APIs through their SDK ─────────────────────────────
	add(group(CatAPI, "stripe", "api.stripe.com", "github.com/stripe/stripe-go", "stripe", "Stripe", "com.stripe"))
	add(group(CatAPI, "twilio", "api.twilio.com", "github.com/twilio/twilio-go", "github.com/sfreiberg/gotwilio", "twilio", "Twilio", "com.twilio"))
	add(group(CatAPI, "mercadopago", "api.mercadopago.com", "github.com/mercadopago/sdk-go", "mercadopago", "MercadoPago", "com.mercadopago"))
	add(group(CatAPI, "paypal", "api.paypal.com", "github.com/plutov/paypal", "@paypal/checkout-server-sdk", "paypalrestsdk"))
	add(group(CatAPI, "openai", "api.openai.com", "github.com/sashabaranov/go-openai", "github.com/openai/openai-go", "openai", "OpenAI", "Azure.AI.OpenAI"))
	add(group(CatAPI, "anthropic", "api.anthropic.com", "github.com/anthropics/anthropic-sdk-go", "@anthropic-ai/sdk", "anthropic", "Anthropic"))
	add(group(CatAPI, "gemini", "generativelanguage.googleapis.com", "github.com/google/generative-ai-go", "google.golang.org/genai", "@google/generative-ai", "@google/genai", "google.generativeai"))
	add(group(CatAPI, "firebase", "firebase.googleapis.com", "firebase.google.com/go", "firebase-admin", "firebase_admin", "FirebaseAdmin", "com.google.firebase"))
	add(group(CatAPI, "slack", "slack.com", "github.com/slack-go/slack", "@slack/web-api", "@slack/bolt", "slack_sdk", "SlackNet"))
	add(group(CatAPI, "telegram", "api.telegram.org", "github.com/go-telegram-bot-api/telegram-bot-api", "gopkg.in/telebot", "telegraf", "node-telegram-bot-api", "telegram", "Telegram.Bot"))
	add(group(CatAPI, "github", "api.github.com", "github.com/google/go-github", "@octokit/rest", "octokit", "Octokit"))
	add(group(CatAPI, "auth0", "auth0.com", "github.com/auth0/go-auth0", "auth0", "Auth0.ManagementApi"))
	add(group(CatAPI, "cognito", "cognito-idp.amazonaws.com", "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider", "@aws-sdk/client-cognito-identity-provider", "Amazon.CognitoIdentityProvider"))
	add(group(CatAPI, "temporal", "", "go.temporal.io/sdk", "Temporalio", "@temporalio/client", "@temporalio/worker", "temporalio", "io.temporal"))
	add(group(CatAPI, "sentry", "sentry.io", "github.com/getsentry/sentry-go", "@sentry/node", "sentry_sdk", "Sentry"))
	add(group(CatAPI, "googleapis", "www.googleapis.com", "google.golang.org/api", "googleapis", "googleapiclient", "Google.Apis"))
	add(group(CatAPI, "secretsmanager", "secretsmanager.amazonaws.com", "github.com/aws/aws-sdk-go-v2/service/secretsmanager", "@aws-sdk/client-secrets-manager", "Amazon.SecretsManager"))
	add(group(CatAPI, "lambda", "lambda.amazonaws.com", "github.com/aws/aws-sdk-go-v2/service/lambda", "@aws-sdk/client-lambda", "Amazon.Lambda.Model"))
	// Longest prefix first: «…/aws-sdk-go-v2/service/s3» before a shorter sibling.
	sort.SliceStable(c, func(i, j int) bool { return len(c[i].prefix) > len(c[j].prefix) })
	return c
}()

// Lookup returns what the library imported as module talks to. A module
// matches a catalog entry when it is that package or one below it
// («github.com/jackc/pgx/v5/pgxpool», «Npgsql.EntityFrameworkCore»).
func Lookup(module string) (Lib, bool) {
	for _, e := range catalog {
		if module == e.prefix || strings.HasPrefix(module, e.prefix+"/") || strings.HasPrefix(module, e.prefix+".") {
			return e.Lib, true
		}
	}
	return Lib{}, false
}

var labels = map[string]string{
	"postgres": "PostgreSQL", "mysql": "MySQL", "mariadb": "MariaDB", "sqlserver": "SQL Server", "oracle": "Oracle", "sqlite": "SQLite",
	"clickhouse": "ClickHouse", "mongodb": "MongoDB", "couchbase": "Couchbase", "cassandra": "Cassandra", "dynamodb": "DynamoDB",
	"firestore": "Firestore", "cosmosdb": "Cosmos DB", "redis": "Redis", "memcached": "Memcached", "etcd": "etcd", "bolt": "BoltDB",
	"badger": "Badger", "elasticsearch": "Elasticsearch", "opensearch": "OpenSearch", "s3": "S3", "gcs": "Google Cloud Storage",
	"azureblob": "Azure Blob Storage", "kafka": "Kafka", "rabbitmq": "RabbitMQ", "nats": "NATS", "sqs": "SQS", "sns": "SNS",
	"pubsub": "Pub/Sub", "servicebus": "Azure Service Bus", "mqtt": "MQTT", "smtp": "SMTP", "ses": "Amazon SES", "sendgrid": "SendGrid",
	"mailgun": "Mailgun", "resend": "Resend", "stripe": "Stripe", "twilio": "Twilio", "mercadopago": "Mercado Pago", "paypal": "PayPal",
	"openai": "OpenAI", "anthropic": "Anthropic", "gemini": "Gemini", "firebase": "Firebase", "slack": "Slack", "telegram": "Telegram",
	"github": "GitHub", "auth0": "Auth0", "cognito": "Amazon Cognito", "sentry": "Sentry", "googleapis": "Google APIs",
	"secretsmanager": "AWS Secrets Manager", "lambda": "AWS Lambda", "temporal": "Temporal",
	"jms": "JMS", "celery": "Celery", "bullmq": "BullMQ", "db": "Base de datos",
}

// Label is the display name of a kind.
func Label(kind string) string {
	if l, ok := labels[kind]; ok {
		return l
	}
	return kind
}

var kindCat = func() map[string]string {
	m := map[string]string{}
	for _, e := range catalog {
		if e.Kind != "" {
			m[e.Kind] = e.Cat
		}
	}
	m["db"] = CatSQL
	return m
}()

// CatOf is the category of a kind ("" when unknown).
func CatOf(kind string) string { return kindCat[kind] }

var byHost = func() map[string]string {
	m := map[string]string{}
	for _, e := range catalog {
		if e.Host != "" {
			m[e.Host] = e.Kind
		}
	}
	return m
}()

// ByHost is the catalogued system behind a public host: api.stripe.com and
// files.stripe.com are Stripe. "" when the host is not in the catalog.
func ByHost(host string) string {
	host = strings.ToLower(host)
	if k, ok := byHost[host]; ok {
		return k
	}
	for h, k := range byHost {
		// the registrable domain of an API host: api.stripe.com → stripe.com
		if i := strings.IndexByte(h, '.'); i > 0 && strings.Count(h, ".") >= 2 && !strings.HasSuffix(h, "amazonaws.com") && !strings.HasSuffix(h, "googleapis.com") {
			if d := h[i+1:]; host == d || strings.HasSuffix(host, "."+d) {
				return k
			}
		}
	}
	return ""
}
