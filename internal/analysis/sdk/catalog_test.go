package sdk

import "testing"

func TestLookup(t *testing.T) {
	cases := []struct{ module, kind, cat string }{
		{"github.com/jackc/pgx/v5/pgxpool", "postgres", CatSQL},
		{"github.com/sijms/go-ora/v2", "oracle", CatSQL},
		{"Oracle.ManagedDataAccess.Client", "oracle", CatSQL},
		{"Microsoft.Data.SqlClient", "sqlserver", CatSQL},
		{"org.mariadb.jdbc", "mariadb", CatSQL},
		{"database/sql", "", CatSQL},
		{"github.com/redis/go-redis/v9", "redis", CatKV},
		{"go.mongodb.org/mongo-driver/mongo", "mongodb", CatDoc},
		{"github.com/aws/aws-sdk-go-v2/service/s3", "s3", CatStorage},
		{"github.com/aws/aws-sdk-go-v2/service/sqs", "sqs", CatQueue},
		{"Azure.Messaging.ServiceBus", "servicebus", CatQueue},
		{"github.com/segmentio/kafka-go", "kafka", CatQueue},
		{"github.com/stripe/stripe-go/v76", "stripe", CatAPI},
		{"net/smtp", "smtp", CatMail},
	}
	for _, c := range cases {
		l, ok := Lookup(c.module)
		if !ok || l.Kind != c.kind || l.Cat != c.cat {
			t.Errorf("%s: got %+v %v", c.module, l, ok)
		}
	}
	for _, m := range []string{"github.com/aws/aws-sdk-go-v2/aws", "net/http", "pgadmin", "redisx/y", "github.com/acme/mysql-tools"} {
		if l, ok := Lookup(m); ok {
			t.Errorf("%s: matched %+v", m, l)
		}
	}
	if ByHost("api.mercadopago.com") != "mercadopago" || ByHost("files.stripe.com") != "stripe" || ByHost("acme.com") != "" {
		t.Error("ByHost")
	}
}
