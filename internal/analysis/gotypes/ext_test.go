package gotypes

import "testing"

func TestExtType(t *testing.T) {
	src := map[string][]byte{
		"internal/data/data.go": []byte(`package data
import ("go.mongodb.org/mongo-driver/mongo"; "database/sql")
var CollectionMail *mongo.Collection
func Open() *sql.DB { return nil }
`),
		"internal/store/s3.go": []byte(`package store
import (
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/redis/go-redis/v9"
	goredis "github.com/go-redis/redis"
	"example.com/app/internal/data"
)
type Store struct { Client *s3.Client; rdb *redis.Client; inner *Inner; name string }
type Inner struct { old *goredis.Client }
func (s *Store) Put() {
	s.Client.PutObject(ctx, in)
	s.rdb.Get(ctx, "k").Result()
	s.inner.old.Set("k", 1)
	s.helper()
	data.CollectionMail.InsertOne(ctx, m)
	db := data.Open()
	db.Query("select 1")
	tx, err := db.Begin()
	tx.Exec("x")
	c := s.rdb
	c.Del(ctx, "k")
}
func (s *Store) helper() {}
func New() {
	client := s3.New(s3.Options{})
	client.HeadBucket(ctx, in)
	var local Store
	local.rdb.Ping(ctx)
}
`),
	}
	g := Build(src)
	cases := []struct{ fn, recv, callee, pkg, typ string }{
		{"Put", "Store", "s.Client.PutObject", "github.com/aws/aws-sdk-go-v2/service/s3", "Client"},
		{"Put", "Store", "s.rdb.Get", "github.com/redis/go-redis/v9", "Client"},
		{"Put", "Store", "s.rdb.Get(ctx, \"k\").Result", "github.com/redis/go-redis/v9", ""},
		{"Put", "Store", "s.inner.old.Set", "github.com/go-redis/redis", "Client"},
		{"Put", "Store", "data.CollectionMail.InsertOne", "go.mongodb.org/mongo-driver/mongo", "Collection"},
		{"Put", "Store", "db.Query", "database/sql", "DB"},
		{"Put", "Store", "tx.Exec", "database/sql", ""},
		{"Put", "Store", "c.Del", "github.com/redis/go-redis/v9", "Client"},
		{"New", "", "client.HeadBucket", "github.com/aws/aws-sdk-go-v2/service/s3", ""},
		{"New", "", "local.rdb.Ping", "github.com/redis/go-redis/v9", "Client"},
	}
	for _, c := range cases {
		e, ok := g.ExtType("internal/store/s3.go", c.fn, c.recv, c.callee)
		if !ok || e.Pkg != c.pkg || e.Type != c.typ {
			t.Errorf("%s: got %+v %v, want %s.%s", c.callee, e, ok, c.pkg, c.typ)
		}
	}
	for _, callee := range []string{"s.helper", "s3.New", "s.name.Len", "unknown.Do"} {
		if e, ok := g.ExtType("internal/store/s3.go", "Put", "Store", callee); ok {
			t.Errorf("%s: resolved to %+v", callee, e)
		}
	}
	if g.Import("internal/store/s3.go", "redis") != "github.com/redis/go-redis/v9" {
		t.Error("import name of go-redis/v9")
	}
}
