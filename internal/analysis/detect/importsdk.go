package detect

import (
	"path"
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/sdk"
)

// JS/TS, Python and the JVM: what a call reaches is decided by what its
// file imports, with the same catalog as Go and C#. A name the file imports
// from an SDK («import { S3Client } from "@aws-sdk/client-s3"», «import
// redis», «import com.mongodb.client.MongoCollection») is a client of that
// system; so is a variable built from it («const s3 = new S3Client()», «r =
// redis.Redis()») or declared with its type («private final AmazonS3 s3»,
// «s3: S3Client»). The variable's own name decides nothing.

type importSDK struct {
	bind map[string]map[string]sdk.Lib // file -> imported name -> library
	vars map[string]map[string]sdk.Lib // file -> variable -> library
	// names are the collections, tables and indexes the code binds to a
	// variable («users = db["users"]», «orders = dynamodb.Table("orders")»),
	// dbs the databases («db = client["shop"]»), by file and variable.
	names map[string]map[string]string
	dbs   map[string]map[string]string
}

var (
	boto3Kinds = map[string]string{"s3": "s3", "sqs": "sqs", "sns": "sns", "dynamodb": "dynamodb", "ses": "ses", "sesv2": "ses"}
	// connecting: «new S3Client()», «createClient()», «MongoClient(uri)», «Redis()», «from_url()»
	impConnectRe = regexp.MustCompile(`(?i)^(?:create\w*client|create\w*pool|createcluster|connect\w*|from_?url|\w*client|\w*pool|redis|strictredis|cluster|minio|s3|dynamodb|elasticsearch|opensearch|storage|firestore|resource|open)$`)
	impPlumbRe   = regexp.MustCompile(`(?i)^(?:close|quit|disconnect|end|destroy|on|once|off|pipe|then|catch|finally|toString|pipeline|multi|duplicate|use|config|configure|db|database|getDatabase|get_database|get_default_database|collection|getCollection|get_collection|bucket|container|table|close_connection|ping|next|hasNext|iterator|stream|map|filter|forEach|toArray|to_list|builder|build|with\w*)$`)
	impWriteRe   = regexp.MustCompile(`(?i)^(?:[hzslrxp]|json|pf|geo|m|get)?_?(?:set|del|unlink|incr|decr|push|pop|add|rem|expire|persist|rename|put|insert|update|upsert|delete|replace|upload|create|remove|copy|bulk|index|write|drop|append|flush|publish|abort|complete|restore|trim|move|store|save)|^findOneAnd|^find_one_and`)
	impBuildRe   = regexp.MustCompile(`(?i)^(?:construct_?event|verify\w*|validate\w*|build\w*|format\w*|parse\w*|is[A-Z_]\w*|to[A-Z_]\w*|encode\w*|decode\w*|sign\w*)$`)
	awsCommandRe = regexp.MustCompile(`new\s+(\w+)Command\b`)
	jsBucketRe   = regexp.MustCompile(`\b(?:Bucket|bucket|Bucket_name|bucket_name|container)\s*[:=]\s*["'` + "`" + `]([A-Za-z0-9][A-Za-z0-9._-]{1,100})["'` + "`" + `]`)
	attrAssignRe = regexp.MustCompile(`(?m)^[ \t]*(?:const|let|var)?[ \t]*(?:this\.|self\.)?([A-Za-z_]\w*)[ \t]*=[ \t]*(?:this\.|self\.)?([A-Za-z_]\w*)(?:\.\w+|\[["'][\w.-]+["']\])[ \t]*;?[ \t]*$`)
	rootRe       = regexp.MustCompile(`^(?:new\s+|await\s+)?(?:this\.|self\.|cls\.)?([A-Za-z_$][\w$]*)`)
)

func importLang(p string) bool {
	if isJSPath(p) {
		return true
	}
	switch path.Ext(p) {
	case ".py", ".java", ".kt":
		return true
	}
	return false
}

// calleeRoot is the first name of a callee, without this/self/new/await.
func calleeRoot(callee string) (root string, rest string) {
	m := rootRe.FindStringSubmatch(callee)
	if m == nil {
		return "", ""
	}
	i := strings.Index(callee, m[1]) + len(m[1])
	return m[1], strings.TrimPrefix(callee[i:], ".")
}

func (d *detector) buildImportSDK() *importSDK {
	x := &importSDK{bind: map[string]map[string]sdk.Lib{}, vars: map[string]map[string]sdk.Lib{}}
	set := func(m map[string]map[string]sdk.Lib, file, name string, l sdk.Lib) {
		if name == "" || name == "_" || name == "*" {
			return
		}
		if m[file] == nil {
			m[file] = map[string]sdk.Lib{}
		}
		if _, dup := m[file][name]; !dup {
			m[file][name] = l
		}
	}
	for _, im := range d.in.Facts.Imports {
		if !importLang(im.Path) {
			continue
		}
		mod := strings.Trim(im.Module, `"'`)
		lib, ok := sdk.Lookup(mod)
		if !ok {
			if mod == "boto3" || mod == "aioboto3" || mod == "botocore" {
				lib, ok = sdk.Lib{Kind: "boto3"}, true
			}
		}
		if !ok {
			continue
		}
		if len(im.Names) == 0 {
			// «import redis», «import a.b.C», «const x = require("y")»
			seg := mod
			if path.Ext(im.Path) == ".py" {
				seg, _, _ = strings.Cut(mod, ".")
			} else if i := strings.LastIndexAny(mod, "./"); i >= 0 {
				seg = mod[i+1:]
			}
			set(x.bind, im.Path, seg, lib)
			continue
		}
		for _, n := range im.Names {
			if i := strings.Index(n, " as "); i >= 0 {
				n = n[i+4:]
			}
			set(x.bind, im.Path, strings.TrimSpace(n), lib)
		}
	}
	if len(x.bind) == 0 {
		return x
	}
	// Variables declared with an imported type: «AmazonS3 s3», «s3: S3Client».
	for file, bs := range x.bind {
		src := string(d.in.Sources[file])
		if src == "" || len(src) > 2<<20 {
			continue
		}
		for name, lib := range bs {
			if lib.Kind == "boto3" || !identRe.MatchString(name) || strings.Contains(name, ".") {
				continue
			}
			q := regexp.QuoteMeta(name)
			re := regexp.MustCompile(`\b([A-Za-z_]\w*)[ \t]*[?!]?:[ \t]*` + q + `\b`) // TS, Python
			if ext := path.Ext(file); ext == ".java" || ext == ".kt" {
				re = regexp.MustCompile(`\b` + q + `(?:<[^<>;(){}\n]*>)?[ \t]+([a-z_]\w*)[ \t]*[;=,)]`)
			}
			for _, m := range re.FindAllStringSubmatch(src, 40) {
				set(x.vars, file, m[1], lib)
			}
		}
	}
	// Variables built from an imported name, then from those («db =
	// client.db("shop")», «users = db.collection("users")»).
	for pass := 0; pass < 2; pass++ {
		for _, c := range d.in.Facts.Calls {
			if c.Assign == "" || x.bind[c.Path] == nil {
				continue
			}
			root, _ := calleeRoot(c.Callee)
			lib, ok := x.bind[c.Path][root]
			if !ok {
				lib, ok = x.vars[c.Path][root]
			}
			if !ok {
				continue
			}
			if lib.Kind == "boto3" {
				// boto3.client("s3"): the service named is the library
				k := ""
				if s := d.strArgs(c); len(s) > 0 {
					k = boto3Kinds[strings.ToLower(s[0])]
				}
				if k == "" {
					continue
				}
				lib = sdk.Lib{Kind: k, Cat: sdk.CatOf(k)}
			}
			v, _ := calleeRoot(c.Assign)
			set(x.vars, c.Path, v, lib)
		}
	}
	// A collection or table taken from a client as an attribute: «users =
	// db.users», «const orders = db["orders"]».
	for file, vs := range x.vars {
		if ext := path.Ext(file); ext == ".java" || ext == ".kt" {
			continue
		}
		for _, m := range attrAssignRe.FindAllStringSubmatch(string(d.in.Sources[file]), 200) {
			if lib, ok := vs[m[2]]; ok && lib.Store() {
				set(x.vars, file, m[1], lib)
			}
		}
	}
	d.importNames(x)
	return x
}

var (
	nameAssignRe = regexp.MustCompile(`(?m)^[ \t]*(?:export[ \t]+)?(?:const|let|var)?[ \t]*(?:this\.|self\.)?([A-Za-z_]\w*)[ \t]*(?::[^=\n]{1,60})?=[ \t]*(?:await[ \t]+)?(?:this\.|self\.)?([A-Za-z_]\w*)(?:\.(\w+)\([ \t]*["']([\w.\-]+)["'][^)\n]*\)|\[["']([\w.\-]+)["']\]|\.([A-Za-z_]\w*))[ \t]*;?[ \t]*$`)
	builtRe      = regexp.MustCompile(`(?m)^[ \t]*(?:export[ \t]+)?(?:const|let|var)?[ \t]*(?:this\.|self\.)?([A-Za-z_]\w*)[ \t]*(?::[^=\n]{1,60})?=[ \t]*(?:await[ \t]+)?(?:new[ \t]+)?([A-Za-z_]\w*)[\w.]*\(`)
	dbOpRe       = regexp.MustCompile(`^(?:db|database|Database|get_database|getDatabase|get_database_client|getDb)$`)
	collOpRe     = regexp.MustCompile(`^(?:collection|Collection|get_collection|getCollection|Table|table|container|Container|get_container_client|getContainer|index|Index|bucket|Bucket)$`)
	collChainRe  = regexp.MustCompile(`\.(?:collection|get_collection|getCollection|Table|container|get_container_client|getContainer)\(\s*["']([\w.\-]+)["']`)
	tableArgRe   = regexp.MustCompile(`\bTableName["']?\s*[:=]\s*["']([\w.\-]+)["']`)
	indexArgRe   = regexp.MustCompile(`\bindex["']?\s*[:=]\s*["']([\w.\-*]+)["']`)
)

// importNames reads the names the code gives to what it stores in: the
// database a client opens, the collection, table or index a variable is.
func (d *detector) importNames(x *importSDK) {
	x.names, x.dbs = map[string]map[string]string{}, map[string]map[string]string{}
	put := func(m map[string]map[string]string, file, k, v string) {
		if m[file] == nil {
			m[file] = map[string]string{}
		}
		if _, dup := m[file][k]; !dup {
			m[file][k] = v
		}
	}
	for file, vs := range x.vars {
		if ext := path.Ext(file); ext == ".java" || ext == ".kt" {
			continue
		}
		src := string(d.in.Sources[file])
		if src == "" || len(src) > 2<<20 {
			continue
		}
		// A variable built from an imported name is a client, not a database.
		clients := map[string]bool{}
		for _, m := range builtRe.FindAllStringSubmatch(src, 200) {
			if _, ok := x.bind[file][m[2]]; ok {
				clients[m[1]] = true
			}
		}
		for _, m := range nameAssignRe.FindAllStringSubmatch(src, 400) {
			lhs, from := m[1], m[2]
			lib, ok := vs[from]
			if !ok || !lib.Store() {
				continue
			}
			name := m[4] + m[5] + m[6]
			switch {
			case m[3] != "" && dbOpRe.MatchString(m[3]):
				put(x.dbs, file, lhs, name)
			case m[3] != "" && collOpRe.MatchString(m[3]):
				put(x.names, file, lhs, name)
				put(x.dbs, file, lhs, x.dbs[file][from])
			case m[3] != "":
				// some other call: not a name
			case clients[from] && lib.Cat == sdk.CatDoc:
				put(x.dbs, file, lhs, name) // client["shop"], client.shop
			case !clients[from] && lib.Cat == sdk.CatDoc && path.Ext(file) == ".py":
				put(x.names, file, lhs, name) // db["users"], db.users
				put(x.dbs, file, lhs, x.dbs[file][from])
			}
		}
	}
}

// importStoreNames puts on an access the names the code gives to what it
// reads or writes.
func (d *detector) importStoreNames(o *model.Outbound, c model.Call, root, rest, text string, lib sdk.Lib) {
	file := c.Path
	if db := d.imp.dbs[file][root]; db != "" && lib.Cat == sdk.CatDoc {
		o.Store = db
	}
	name := d.imp.names[file][root]
	if name == "" {
		if m := collChainRe.FindStringSubmatch(c.Callee); m != nil {
			name = m[1]
		}
	}
	if name == "" {
		if m := tableArgRe.FindStringSubmatch(text); m != nil {
			name = m[1]
		} else if lib.Cat == sdk.CatSearch {
			if m := indexArgRe.FindStringSubmatch(text); m != nil {
				name = m[1]
			}
		}
	}
	// db.users.find_one(…): the attribute between the database and the call
	if name == "" && lib.Cat == sdk.CatDoc && path.Ext(file) == ".py" && !strings.ContainsAny(rest, "()[]") {
		if parts := strings.Split(rest, "."); len(parts) == 2 {
			if _, isDB := d.imp.dbs[file][root]; isDB {
				name = parts[0]
			}
		}
	}
	if name != "" {
		o.Tables = []string{name}
	}
}

// importSDKOut is goSDKOut for the languages whose imports say what a name
// is. It reports whether the call was a use of a catalogued SDK.
func (d *detector) importSDKOut(c model.Call, recv string, ev model.Evidence) (handled bool, lib sdk.Lib) {
	if !importLang(c.Path) {
		return false, sdk.Lib{}
	}
	if d.imp == nil {
		d.imp = d.buildImportSDK()
	}
	if d.imp.bind[c.Path] == nil {
		return false, sdk.Lib{}
	}
	root, rest := calleeRoot(c.Callee)
	if root == "" {
		return false, sdk.Lib{}
	}
	lib, isVar := d.imp.vars[c.Path][root]
	pkgCall := false
	if !isVar {
		var ok bool
		if lib, ok = d.imp.bind[c.Path][root]; !ok {
			return false, sdk.Lib{}
		}
		pkgCall = true
	}
	if lib.Kind == "boto3" {
		return false, sdk.Lib{}
	}
	switch lib.Cat {
	case sdk.CatDoc, sdk.CatKV, sdk.CatSearch, sdk.CatStorage:
		if pkgCall {
			// The class or module itself: building the client connects.
			// («new PutObjectCommand()» builds a request, not a client.)
			if !strings.Contains(rest, ".") && impConnectRe.MatchString(c.Name) {
				d.addOut(model.Outbound{Kind: model.OutDB, DB: lib.Kind, Method: "connect", FromFunc: c.Func, Resolved: true, Evidence: ev})
			}
			return true, lib
		}
		if impPlumbRe.MatchString(c.Name) {
			return true, lib
		}
		if d.messagingOut(c, recv, ev) {
			return true, lib // Redis used as a broker
		}
		o := model.Outbound{Kind: model.OutDB, DB: lib.Kind, Method: c.Name, Access: "read", FromFunc: c.Func, Resolved: true, Evidence: ev}
		text := ""
		for _, a := range c.Args {
			if a.Key != "" {
				text += a.Key + "=" // put_item(TableName="orders")
			}
			if a.Kind == "string" {
				text += `"` + a.Value + `" `
				continue
			}
			text += a.Value + " "
		}
		if m := awsCommandRe.FindStringSubmatch(text); m != nil {
			o.Method = m[1] // s3.send(new PutObjectCommand({…}))
		}
		if impWriteRe.MatchString(o.Method) {
			o.Access = "write"
		}
		if lib.Cat == sdk.CatStorage {
			if m := jsBucketRe.FindStringSubmatch(text); m != nil {
				o.Store = m[1]
			}
		} else {
			d.importStoreNames(&o, c, root, rest, text, lib)
		}
		d.addOut(o)
		return true, lib
	case sdk.CatMail, sdk.CatAPI:
		if c.New || pkgCall && rest == "" || impPlumbRe.MatchString(c.Name) || impBuildRe.MatchString(c.Name) || pkgCall && rest == c.Name && impConnectRe.MatchString(c.Name) {
			return true, lib // building the client or a request is not calling
		}
		op := c.Name
		if parts := strings.Split(rest, "."); len(parts) >= 2 && !strings.ContainsAny(rest, "()") {
			op = strings.Join(parts[len(parts)-2:], ".") // charges.create
		}
		d.addOut(model.Outbound{Kind: model.OutHTTP, System: lib.Kind, Host: lib.Host, Op: op, FromFunc: c.Func, Resolved: true, Evidence: ev})
		return true, lib
	}
	return false, lib
}
