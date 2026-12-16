package datamodel

import (
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/graph"
	"testing"
)

// Flask-SQLAlchemy: db.Model classes without __tablename__ and db.Table
// association tables (real case: a Flask catalog app).
func TestFlaskSQLAlchemyModels(t *testing.T) {
	dm := build(t, map[string]map[string]string{"shop": {
		"models.py": `from flask_security import UserMixin, RoleMixin
from config import db

roles_users = db.Table(
    'roles_users',
    db.Column('user_id', db.Integer(), db.ForeignKey('user.id')),
    db.Column('role_id', db.Integer(), db.ForeignKey('role.id')),
    db.PrimaryKeyConstraint('user_id', 'role_id', name='pk_user_id_role_id')
)


class ToDicDb():
    def as_dict(self):
        return {}


class Role(db.Model, ToDicDb, RoleMixin):
    id = db.Column(db.Integer(), primary_key=True)
    name = db.Column(db.String(80), unique=True)


class User(db.Model, ToDicDb, UserMixin):
    id = db.Column(db.Integer, primary_key=True)
    email = db.Column(db.String(255), unique=True)
    password = db.Column(db.String(255))
    roles = db.relationship('Role', secondary=roles_users)


class OrderHeader(db.Model):
    id = db.Column(db.Integer, primary_key=True)
    user_id = db.Column(db.Integer, db.ForeignKey('user.id'), nullable=False)
`,
	}})
	var names []string
	for _, tb := range dm.Tables {
		names = append(names, tb.Name)
	}
	sort.Strings(names)
	want := []string{"order_header", "role", "roles_users", "user"}
	if len(names) != len(want) {
		t.Fatalf("tablas %v, quiero %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("tablas %v, quiero %v", names, want)
		}
	}
	fk := 0
	for _, r := range dm.Relations {
		if r.Kind == RelFK {
			fk++
		}
	}
	if fk < 3 {
		t.Fatalf("relaciones FK: %d (%+v), quiero ≥ 3", fk, dm.Relations)
	}
	plain := false
	for _, s := range dm.Sensitive {
		if s.Rule == RulePlaintext && s.Column == "password" {
			plain = true
		}
	}
	if !plain {
		t.Fatal("password en texto plano no marcado")
	}
}

// The engine comes from the connection URI when no driver import says it
// (real case: a Flask app with SQLALCHEMY_DATABASE_URI = "sqlite:///…" showed
// the generic "Base de datos").
func TestEngineFromConnectionURI(t *testing.T) {
	// No compose/infra and no driver import: only the URI in code.
	srcs := map[string]map[string][]byte{"shop": {
		"config.py": []byte("app.config[\"SQLALCHEMY_DATABASE_URI\"] = \"sqlite:///file_store.db\"\n"),
		"models.py": []byte("from config import db\n\n\nclass Role(db.Model):\n    id = db.Column(db.Integer, primary_key=True)\n"),
	}}
	dm := Build([]model.RepoResult{{Repo: model.RepoRef{Name: "shop"}}}, srcs, graph.Topology{})
	if len(dm.Tables) != 1 || !strings.HasPrefix(dm.Tables[0].ID, "sqlite:") {
		t.Fatalf("tablas %+v, quiero una tabla sqlite:", dm.Tables)
	}
}
