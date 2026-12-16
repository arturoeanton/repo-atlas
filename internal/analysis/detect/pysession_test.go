package detect

import "testing"

// SQLAlchemy sessions are not HTTP clients: «db.session.delete(category)»
// used to become a DELETE to «API externa (URL dinámica)».
func TestPythonORMSessionIsNotHTTP(t *testing.T) {
	r := runSrc(t, map[string]string{
		"app.py": `from flask import Flask
from models import db, Category
import requests

app = Flask(__name__)


@app.route("/api/category/<cid>", methods=["DELETE"])
def drop(cid):
    category = Category.query.get(cid)
    db.session.delete(category)
    db.session.commit()
    requests.post("https://hooks.example.com/notify", json={"id": cid})
    return {"status": "success"}
`,
		"worker.py": `import requests

session = requests.Session()


def ping():
    return session.get("https://status.example.com/health")
`,
		"repo.py": `from sqlalchemy.orm import Session


def load(session: Session, id):
    return session.get(Item, id)
`,
	})
	var hosts []string
	for _, o := range r.Outbounds {
		if o.Kind != "http" {
			continue
		}
		if o.Host == "" {
			t.Errorf("ORM call taken as HTTP: %+v", o)
		}
		hosts = append(hosts, o.Method+" "+o.Host)
	}
	want := map[string]bool{"POST hooks.example.com": true, "GET status.example.com": true}
	if len(hosts) != len(want) {
		t.Fatalf("outbounds = %v", hosts)
	}
	for _, h := range hosts {
		if !want[h] {
			t.Errorf("unexpected outbound %q", h)
		}
	}
}
