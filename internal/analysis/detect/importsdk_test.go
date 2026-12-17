package detect

import "testing"

// What a file imports says what its names are, in every language.
func TestImportSDKTypeScript(t *testing.T) {
	r := runSrc(t, map[string]string{
		"src/files.ts": `import { S3Client, PutObjectCommand } from "@aws-sdk/client-s3";
import Stripe from "stripe";
import { createClient } from "redis";

const thing = new S3Client({});
const pay = new Stripe(process.env.KEY!);
const cache = createClient();

export async function save(body: Buffer) {
  await thing.send(new PutObjectCommand({ Bucket: "acme-files", Key: "a", Body: body }));
  await pay.charges.create({ amount: 1 });
  await cache.get("k");
  pay.webhooks.constructEvent(body, "sig", "secret");
}
`,
	})
	wantSet(t, outs(r), "db s3 connect", "db s3 PutObject", "db redis connect", "db redis get", "api stripe charges.create")
	for _, o := range r.Outbounds {
		if o.DB == "s3" && o.Method == "PutObject" && (o.Store != "acme-files" || o.Access != "write") {
			t.Errorf("bucket/access: %+v", o)
		}
	}
}

func TestImportSDKPython(t *testing.T) {
	r := runSrc(t, map[string]string{
		"app/store.py": `import boto3
import redis
from pymongo import MongoClient
from openai import OpenAI

s3 = boto3.client("s3")
r = redis.Redis()
mongo = MongoClient("mongodb://x")
db = mongo.get_database("shop")
users = db.users
ai = OpenAI()


def save(data):
    s3.put_object(Bucket="acme-files", Key="a", Body=data)
    r.set("k", "v")
    users.insert_one({"a": 1})
    ai.chat.completions.create(model="m", messages=[])
`,
	})
	wantSet(t, outs(r), "db s3 put_object", "db redis connect", "db redis set", "db mongodb connect", "db mongodb insert_one", "api openai completions.create")
}

func TestImportSDKJava(t *testing.T) {
	r := runSrc(t, map[string]string{
		"src/main/java/com/acme/Files.java": `package com.acme;

import software.amazon.awssdk.services.s3.S3Client;
import software.amazon.awssdk.services.s3.model.PutObjectRequest;
import com.mongodb.client.MongoCollection;

public class Files {
    private final S3Client thing;
    private final MongoCollection<Doc> docs;
    private final Helper helper;

    public Files(S3Client thing, MongoCollection<Doc> docs, Helper helper) {
        this.thing = thing;
        this.docs = docs;
        this.helper = helper;
    }

    public void save(byte[] b) {
        thing.putObject(PutObjectRequest.builder().build(), null);
        docs.insertOne(new Doc());
        helper.putObject(b);
    }
}
`,
	})
	wantSet(t, outs(r), "db s3 putObject", "db mongodb insertOne")
}
