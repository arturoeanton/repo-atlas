package datamodel

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Sensitive data categories.
const (
	CatPII        = "pii"
	CatSecret     = "secret"
	CatFinancial  = "financial"
	CatCredential = "credential"
)

var (
	credWords   = set("password", "passwd", "pwd", "contrasena", "clave", "passcode", "pin")
	secretWords = set("secret", "token", "apikey", "privatekey")
	hashedWords = set("hash", "hashed", "digest", "encrypted", "enc", "cipher", "ciphertext", "bcrypt", "argon2", "scrypt", "salted", "hmac")
	notSecret   = set("type", "expires", "expiry", "expiration", "count", "at", "kind", "length", "len", "ttl", "id", "url", "name", "version")
	cardWords   = set("card", "tarjeta", "pan", "cvv", "cvc", "cvv2")
	finWords    = set("iban", "cbu", "cvu", "salary", "sueldo", "salario", "swift", "bic", "routing")
	piiWords    = map[string]string{
		"email": "email", "mail": "email", "phone": "teléfono", "telefono": "teléfono", "telephone": "teléfono", "mobile": "teléfono", "celular": "teléfono", "cellphone": "teléfono",
		"address": "dirección", "direccion": "dirección", "domicilio": "dirección", "street": "dirección", "calle": "dirección",
		"dni": "documento", "cuit": "documento", "cuil": "documento", "ssn": "documento", "nif": "documento", "rut": "documento", "nie": "documento", "curp": "documento", "rfc": "documento", "cpf": "documento",
		"passport": "documento", "pasaporte": "documento",
		"birth": "nacimiento", "birthdate": "nacimiento", "birthday": "nacimiento", "dob": "nacimiento", "nacimiento": "nacimiento",
		"firstname": "nombre", "lastname": "nombre", "fullname": "nombre", "surname": "nombre", "apellido": "nombre", "apellidos": "nombre",
		"ip": "IP",
	}
	piiPairs = map[string]string{
		"first_name": "nombre", "last_name": "nombre", "full_name": "nombre", "middle_name": "nombre", "nombre_completo": "nombre",
		"tax_id": "documento", "taxid": "documento", "national_id": "documento", "document_number": "documento", "documento": "documento", "nro_documento": "documento", "numero_documento": "documento",
	}
	piiMetaWords = set("at", "verified", "sent", "count", "enabled", "confirmed", "type", "status", "template", "format", "provider", "domain",
		"pattern", "regex", "prefix", "suffix", "settings", "preference", "preferences", "optin", "opt", "notifications", "label", "subject",
		"validated", "visible", "public", "mask", "kind", "source", "id")
	coarseAddr = set("city", "country", "state", "province", "region", "zip", "zipcode", "postal", "postcode", "locality", "county")
	splitRe    = regexp.MustCompile(`[^a-z0-9]+`)
)

func set(xs ...string) map[string]bool {
	m := map[string]bool{}
	for _, x := range xs {
		m[x] = true
	}
	return m
}

// classify returns the sensitive category of a column name, a Spanish label
// and whether it looks hashed/encrypted (secrets) or high-risk (financial).
func classify(name string) (cat, label string, flag bool) {
	sn := strings.ToLower(snake(name))
	segs := splitRe.Split(sn, -1)
	has := func(m map[string]bool) bool {
		for _, s := range segs {
			if m[s] {
				return true
			}
		}
		return false
	}
	joined := strings.ReplaceAll(sn, "_", "")
	if has(notSecret) && !has(credWords) {
		// token_type, secret_expires_at… are metadata, not the secret.
	} else if has(credWords) || has(secretWords) || strings.Contains(joined, "apikey") || strings.Contains(joined, "privatekey") || strings.Contains(joined, "clientsecret") {
		cat = CatSecret
		if has(credWords) {
			cat = CatCredential
		}
		return cat, "secreto", has(hashedWords)
	}
	if has(cardWords) {
		if has(set("id", "ref", "brand", "type", "count")) {
			return "", "", false // identifiers and metadata, not card data
		}
		last4 := strings.Contains(joined, "last4") || strings.Contains(joined, "ultimos4") || has(set("holder", "expiry", "exp", "token"))
		return CatFinancial, "tarjeta", !last4
	}
	if has(finWords) || strings.Contains(sn, "account_number") || strings.Contains(sn, "numero_cuenta") {
		return CatFinancial, "cuenta o salario", false
	}
	for k, v := range piiPairs {
		if sn == k || strings.HasSuffix(sn, "_"+k) {
			return CatPII, v, false
		}
	}
	// Metadata about the data, not the data: email_template, phone_verified,
	// email_enabled, address_format… And the coarse parts of an address
	// (Address_City, address_country) do not identify a person.
	if last := segs[len(segs)-1]; piiMetaWords[last] || len(segs) > 1 && has(set("address", "direccion")) && coarseAddr[last] {
		return "", "", false
	}
	for _, s := range segs {
		if v, ok := piiWords[s]; ok {
			if s == "ip" && !strings.Contains(sn, "ip_address") && sn != "ip" && !strings.HasPrefix(sn, "ip_") {
				continue
			}
			if s == "address" && has(set("mac", "wallet", "contract")) {
				continue
			}
			return CatPII, v, false
		}
	}
	return "", "", false
}

func sensitive(dm *DataModel, tables map[string]*tableAcc, concat, unboundedNoSQL []rawQuery) []Sensitive {
	var out []Sensitive
	// Columns.
	for i := range dm.Tables {
		t := &dm.Tables[i]
		a := tables[t.ID]
		for j := range t.Columns {
			c := &t.Columns[j]
			if c.FK != nil {
				continue // a reference, not the data itself
			}
			cat, label, flag := classify(c.Name)
			if cat == "" {
				continue
			}
			c.Sensitive = cat
			ev := a.cols[strings.ToLower(c.Name)].ev
			if ev.Path == "" && len(t.Evidence) > 0 {
				ev = t.Evidence[0]
			}
			s := Sensitive{TableID: t.ID, Column: c.Name, Evidence: ev}
			ref := t.Name + "." + c.Name
			switch cat {
			case CatSecret, CatCredential:
				if flag {
					s.Rule, s.Severity, s.Title = RuleSecret, model.SevMedium, "Secreto almacenado con hash o cifrado: "+ref
				} else {
					s.Rule, s.Severity, s.Title = RulePlaintext, model.SevHigh, "Posible secreto en texto plano: "+ref+" (el nombre no indica hash ni cifrado)"
				}
			case CatFinancial:
				s.Rule, s.Severity, s.Title = RulePII, model.SevMedium, "Dato financiero ("+label+"): "+ref
				if flag {
					s.Severity, s.Title = model.SevHigh, "Dato de tarjeta (PCI): "+ref
				} else if label == "tarjeta" {
					s.Title = "Dato parcial de tarjeta: " + ref
				}
			default:
				s.Rule, s.Severity, s.Title = RulePII, model.SevMedium, "Dato personal ("+label+"): "+ref
			}
			s.ID = s.Rule + ":" + t.ID + "." + c.Name
			out = append(out, s)
		}
		// Tables declared by DDL without a primary key.
		if a.pkKnown {
			pk := false
			for _, c := range t.Columns {
				pk = pk || c.PK
			}
			if !pk {
				ev := t.Evidence[0]
				for _, e := range a.defEv {
					ev = e
					break
				}
				out = append(out, Sensitive{ID: RuleNoPK + ":" + t.ID, Rule: RuleNoPK, Severity: model.SevMedium, Title: "La tabla " + t.Name + " no tiene clave primaria", TableID: t.ID, Evidence: ev})
			}
		}
		// Tables written by more than one repo: one point per writer, citing
		// one of its writes.
		if len(t.Writers) > 1 {
			for _, w := range t.Writers {
				for _, q := range dm.Queries {
					if q.Repo == w && q.Access == "write" && contains(q.TableIDs, t.ID) {
						others := []string{}
						for _, o := range t.Writers {
							if o != w {
								others = append(others, o)
							}
						}
						out = append(out, Sensitive{ID: RuleShared + ":" + t.ID + ":" + w, Rule: RuleShared, Severity: model.SevMedium,
							Title: fmt.Sprintf("%s escribe %s, que también escribe %s", w, t.Name, strings.Join(others, ", ")), TableID: t.ID, Evidence: q.Evidence})
						break
					}
				}
			}
		}
	}
	// Queries.
	unbounded := regexp.MustCompile(`(?is)^\s*(UPDATE|DELETE)\b`)
	where := regexp.MustCompile(`(?i)\bWHERE\b`)
	inTx := regexp.MustCompile(`\b(tx|txn|trx|transaction)\.\w*(Exec|Query|execute)`)
	star := regexp.MustCompile(`(?i)\bSELECT\s+(?:DISTINCT\s+)?(?:\w+\.)?\*`)
	for _, q := range dm.Queries {
		first := ""
		if len(q.TableIDs) > 0 {
			first = q.TableIDs[0]
		}
		if unbounded.MatchString(q.SQL) && !where.MatchString(q.SQL) && !strings.HasSuffix(q.SQL, "…") {
			sev, title := model.SevHigh, q.Op+" sin WHERE: afecta todas las filas"
			if inTx.MatchString(q.Evidence.Snippet) {
				// e.g. "UPDATE … SET is_default = 0" before setting one: often intended.
				sev, title = model.SevMedium, title+" (dentro de una transacción: confirmar que sea intencional)"
			}
			out = append(out, Sensitive{ID: RuleUnbounded + ":" + q.ID, Rule: RuleUnbounded, Severity: sev, Title: title, TableID: first, Evidence: q.Evidence})
		}
		if star.MatchString(q.SQL) {
			out = append(out, Sensitive{ID: RuleSelectAll + ":" + q.ID, Rule: RuleSelectAll, Severity: model.SevLow, Title: "SELECT * trae todas las columnas (incluidas las sensibles)", TableID: first, Evidence: q.Evidence})
		}
	}
	for _, q := range concat {
		first := ""
		if len(q.TableIDs) > 0 {
			first = q.TableIDs[0]
		}
		out = append(out, Sensitive{ID: RuleConcat + ":" + q.ID, Rule: RuleConcat, Severity: model.SevHigh,
			Title: "SQL armado con valores no constantes (" + q.Concat + "): riesgo de inyección; usa parámetros", TableID: first, Evidence: q.Evidence})
	}
	for _, q := range unboundedNoSQL {
		first := ""
		if len(q.TableIDs) > 0 {
			first = q.TableIDs[0]
		}
		out = append(out, Sensitive{ID: RuleUnbounded + ":" + q.ID, Rule: RuleUnbounded, Severity: model.SevHigh, Title: q.Unbounded, TableID: first, Evidence: q.Evidence})
	}
	rank := map[string]int{model.SevHigh: 0, model.SevMedium: 1, model.SevLow: 2}
	sort.SliceStable(out, func(i, j int) bool {
		if rank[out[i].Severity] != rank[out[j].Severity] {
			return rank[out[i].Severity] < rank[out[j].Severity]
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}
