package detect

import (
	"fmt"
	"sort"
	"testing"
)

// The names the code gives to what it stores in, outside SQL: the Mongo
// database and collection, the DynamoDB table, the Elasticsearch index.
func TestNoSQLNames(t *testing.T) {
	r := runSrc(t, map[string]string{
		"app/store.py": `import boto3
from pymongo import MongoClient
from elasticsearch import Elasticsearch

dynamodb = boto3.resource("dynamodb")
orders = dynamodb.Table("orders")
ddb = boto3.client("dynamodb")
mongo = MongoClient("mongodb://x")
db = mongo["shop"]
users = db["users"]
es = Elasticsearch("http://es:9200")


def save(o):
    orders.put_item(Item=o)
    ddb.get_item(TableName="carts", Key={})
    users.insert_one(o)
    db.audit.find_one({})
    es.index(index="products", document=o)
    es.search(index="products", query={})
`,
		"src/store.ts": `import { MongoClient } from "mongodb";
import { DynamoDBClient, PutItemCommand } from "@aws-sdk/client-dynamodb";
import { DynamoDBDocumentClient, GetCommand } from "@aws-sdk/lib-dynamodb";
import { Client } from "@elastic/elasticsearch";

const mongo = new MongoClient(process.env.MONGO_URL!);
const db = mongo.db("shop");
const users = db.collection("users");
const ddb = new DynamoDBClient({});
const doc = DynamoDBDocumentClient.from(ddb);
const es = new Client({ node: "http://es:9200" });

export async function save(o: any) {
  await users.insertOne(o);
  await db.collection("audit").findOne({});
  await ddb.send(new PutItemCommand({ TableName: "orders", Item: o }));
  await doc.send(new GetCommand({ TableName: "carts", Key: {} }));
  await es.index({ index: "products", document: o });
}
`,
	})
	var got []string
	for _, o := range r.Outbounds {
		if o.Method == "connect" {
			continue
		}
		got = append(got, fmt.Sprintf("%s %s %s store=%s tables=%v %s", o.Evidence.Path, o.DB, o.Method, o.Store, o.Tables, o.Access))
	}
	sort.Strings(got)
	wantExactly(t, got,
		"app/store.py dynamodb put_item store= tables=[orders] write",
		"app/store.py dynamodb get_item store= tables=[carts] read",
		"app/store.py mongodb insert_one store=shop tables=[users] write",
		"app/store.py mongodb find_one store=shop tables=[audit] read",
		"app/store.py elasticsearch index store= tables=[products] write",
		"app/store.py elasticsearch search store= tables=[products] read",
		"src/store.ts mongodb insertOne store=shop tables=[users] write",
		"src/store.ts mongodb findOne store=shop tables=[audit] read",
		"src/store.ts dynamodb PutItem store= tables=[orders] write",
		"src/store.ts dynamodb Get store= tables=[carts] read",
		"src/store.ts elasticsearch index store= tables=[products] write",
	)
}
