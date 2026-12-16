package datamodel

import (
	"strings"
	"testing"
)

func tableByID(dm DataModel, id string) *Table {
	for i := range dm.Tables {
		if dm.Tables[i].ID == id {
			return &dm.Tables[i]
		}
	}
	return nil
}

func queriesOf(dm DataModel, id string) []string {
	var out []string
	for _, q := range dm.Queries {
		for _, t := range q.TableIDs {
			if t == id {
				out = append(out, q.Op+" "+q.Access+" "+q.ORM)
			}
		}
	}
	return out
}

func TestMongoGoDriver(t *testing.T) {
	dm := build(t, map[string]map[string]string{"users-svc": {
		"store/users.go": `package store

import "go.mongodb.org/mongo-driver/mongo"

type User struct {
	ID    string ` + "`bson:\"_id\"`" + `
	Email string ` + "`bson:\"email\"`" + `
	Name  string ` + "`bson:\"name,omitempty\"`" + `
}

type Store struct{ users *mongo.Collection }

func New(client *mongo.Client) *Store {
	return &Store{users: client.Database("app").Collection("users")}
}

func (s *Store) Create(ctx context.Context, u User) error {
	_, err := client.Database("app").Collection("users").InsertOne(ctx, &User{Email: u.Email})
	return err
}

func (s *Store) Purge(ctx context.Context) {
	coll := client.Database("app").Collection("users")
	coll.DeleteMany(ctx, bson.M{})
	coll.Find(ctx, bson.M{"email": "x"})
}
`,
	}})
	tb := tableByID(dm, "mongodb:users")
	if tb == nil || tb.Kind != KindCollection || tb.DB != "infra:mongodb" || tb.Entity != "User" {
		t.Fatalf("users: %+v", tb)
	}
	want(t, cols(t, dm, "mongodb:users"), "_id PK !, email #pii, name")
	wantIn(t, queriesOf(dm, "mongodb:users"), "INSERT write mongodb", "DELETE write mongodb", "SELECT read mongodb")
	found := false
	for _, s := range dm.Sensitive {
		if s.Rule == RuleUnbounded && s.TableID == "mongodb:users" && strings.Contains(s.Title, "DeleteMany") {
			found = true
		}
	}
	if !found {
		t.Errorf("no unbounded DeleteMany in %v", rules(dm))
	}
}

func TestMongoose(t *testing.T) {
	dm := build(t, map[string]map[string]string{"shop": {
		"models/order.js": `const mongoose = require('mongoose')

const OrderSchema = new mongoose.Schema({
  customer: { type: mongoose.Schema.Types.ObjectId, ref: 'Customer', required: true },
  total: Number,
  code: { type: String, unique: true },
})
const CustomerSchema = new mongoose.Schema({ email: String })

const Order = mongoose.model('Order', OrderSchema)
mongoose.model('Customer', CustomerSchema)

async function cleanup() {
  await Order.updateMany({}, { $set: { archived: true } })
  return Order.find({ total: { $gt: 10 } })
}
`,
	}})
	want(t, cols(t, dm, "mongodb:orders"), "_id PK !, customer ! ->mongodb:customers._id, total, code U")
	wantIn(t, rels(dm), "mongodb:orders.customer->mongodb:customers._id orm N:1 alta")
	wantIn(t, queriesOf(dm, "mongodb:orders"), "UPDATE write mongodb", "SELECT read mongodb")
	wantIn(t, rules(dm), "unbounded-write alto mongodb:orders.")
}

func TestMongoPythonSpringCSharp(t *testing.T) {
	dm := build(t, map[string]map[string]string{"multi": {
		"app/db.py": `from pymongo import MongoClient
db = MongoClient()["app"]
events = db["events"]

def last():
    return events.find_one({})

def log(e):
    db.audit.insert_one(e)
`,
		"src/main/java/acme/Profile.java": `package acme;
import org.springframework.data.mongodb.core.mapping.Document;

@Document(collection = "profiles")
public class Profile {
    @Id
    private String id;
    @Field("display_name")
    private String displayName;
    @Indexed(unique = true)
    private String email;
}
`,
		"Data/Repo.cs": `using MongoDB.Driver;
class Repo {
    IMongoCollection<Invoice> invoices = database.GetCollection<Invoice>("invoices");
    void Clear() { invoices.DeleteMany(FilterDefinition<Invoice>.Empty); }
}
`,
	}})
	for _, id := range []string{"mongodb:events", "mongodb:audit", "mongodb:profiles", "mongodb:invoices"} {
		if tableByID(dm, id) == nil {
			t.Errorf("missing %s", id)
		}
	}
	want(t, cols(t, dm, "mongodb:profiles"), "id PK !, display_name, email U #pii")
	wantIn(t, queriesOf(dm, "mongodb:events"), "SELECT read mongodb")
	wantIn(t, queriesOf(dm, "mongodb:audit"), "INSERT write mongodb")
	wantIn(t, queriesOf(dm, "mongodb:invoices"), "DELETE write mongodb")
	if tb := tableByID(dm, "mongodb:invoices"); tb == nil || tb.Entity != "Invoice" {
		t.Errorf("invoices entity: %+v", tb)
	}
}

func TestCouchbaseGocb(t *testing.T) {
	dm := build(t, map[string]map[string]string{"scim": {
		"store/cb.go": `package store

import "github.com/couchbase/gocb/v2"

const uniqueScope = "_unique"

func (s *Store) collection(bucket string) *gocb.Collection {
	return s.cluster.Bucket(bucket).DefaultCollection()
}

func (s *Store) claims() *gocb.Collection {
	return s.cluster.Bucket("scim").Scope(uniqueScope).Collection("claims")
}

func (s *Store) Get(bucket, id string) error {
	_, err := s.collection(bucket).Get(id, nil)
	return err
}

func (s *Store) Claim(id string) error {
	_, err := s.claims().Insert(id, nil, nil)
	return err
}

func (s *Store) Search(phys string) error {
	query := "SELECT id FROM ` + "`" + `" + phys + "` + "`" + ` WHERE name = $1"
	_, err := s.cluster.Query(query, nil)
	_, err = s.cluster.Query("SELECT * FROM ` + "`users`" + ` LIMIT 1", nil)
	return err
}
`,
	}})
	dyn := tableByID(dm, "couchbase:{bucket}")
	if dyn == nil || dyn.Kind != KindBucket || dyn.DB != "infra:couchbase" {
		t.Fatalf("dynamic bucket: %+v (tables %v)", dyn, dm.Tables)
	}
	if tb := tableByID(dm, "couchbase:users"); tb == nil {
		t.Error("missing users bucket from N1QL")
	}
	wantIn(t, queriesOf(dm, "couchbase:{bucket}"), "SELECT read couchbase")
	wantIn(t, queriesOf(dm, "couchbase:scim._unique.claims"), "INSERT write couchbase")
	if tb := tableByID(dm, "couchbase:scim._unique.claims"); tb == nil || tb.Kind != KindCollection {
		t.Errorf("claims: %+v", tb)
	}
}

func TestRedisKeyPatterns(t *testing.T) {
	dm := build(t, map[string]map[string]string{"api": {
		"cache/cache.go": `package cache

import "github.com/redis/go-redis/v9"

func Save(ctx context.Context, rdb *redis.Client, id string) {
	rdb.Set(ctx, "session:"+id, "x", 0)
	rdb.Set(ctx, fmt.Sprintf("cache:user:%s", id), "x", time.Hour)
	rdb.HSet(ctx, "user:"+id+":profile", "name", "x")
	c.Set("gin-key", 1) // gin context, not redis
}
`,
		"worker.js": `const Redis = require('ioredis')
const redis = new Redis()
async function run(id) {
  await redis.get(` + "`session:${id}`" + `)
  await redis.lpush('jobs', id)
}
`,
	}})
	var got []string
	for _, k := range dm.KeyPatterns {
		got = append(got, k.Pattern+" "+k.Structure+" ttl="+map[bool]string{true: "si", false: "no"}[k.TTL]+" w="+strings.Join(k.Writers, ",")+" r="+strings.Join(k.Readers, ","))
	}
	wantIn(t, got, "session:* string ttl=no w=api r=api", "cache:user:* string ttl=si w=api r=", "user:*:profile hash ttl=no w=api r=", "jobs list ttl=no w=api r=")
	if len(got) != 4 {
		t.Errorf("patterns %v", got)
	}
	wantIn(t, rules(dm), "redis-no-ttl bajo .")
	ok := false
	for _, d := range dm.Databases {
		ok = ok || d.ID == "infra:redis" && d.Label == "Redis"
	}
	if !ok {
		t.Errorf("databases %+v", dm.Databases)
	}
	if f := dm.Filter(func(string) bool { return false }); len(f.KeyPatterns) != 0 {
		t.Error("key patterns of hidden repos")
	}
}

func TestDynamoAndElasticsearch(t *testing.T) {
	dm := build(t, map[string]map[string]string{"svc": {
		"db.go": `package db
import "github.com/aws/aws-sdk-go-v2/service/dynamodb"
func put() { client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String("orders")}) }
`,
		"search.js": `const { Client } = require('@elastic/elasticsearch')
await client.index({ index: 'products', document: p })
`,
	}})
	if tb := tableByID(dm, "dynamodb:orders"); tb == nil || tb.Kind != KindTable {
		t.Errorf("dynamo: %+v", tb)
	}
	if tb := tableByID(dm, "elasticsearch:products"); tb == nil || tb.Kind != KindIndex {
		t.Errorf("es: %+v", tb)
	}
}
