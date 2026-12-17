package detect

import (
	"regexp"
	"slices"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/gotypes"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/sdk"
)

// Calls on SDK values, decided by the type the code declares. «s.Client» is
// S3 because its field is a *s3.Client, «rdb» is Redis because it came from
// redis.NewClient: the import path of the type says what is on the other
// side. A variable's name decides nothing here.

// goLib is the catalogued library the receiver of a Go call belongs to.
// pkgCall is true when the call is a function of the package itself
// (smtp.SendMail, stripe.New) and not a method of one of its values.
func (d *detector) goLib(c model.Call) (lib sdk.Lib, pkgCall, ok bool) {
	if !strings.HasSuffix(c.Path, ".go") || !strings.Contains(c.Callee, ".") {
		return sdk.Lib{}, false, false
	}
	if d.gt == nil {
		d.gt = gotypes.Build(d.in.Sources)
	}
	fn := d.funcs[c.Func]
	if e, found := d.gt.ExtType(c.Path, fn.Name, fn.Class, c.Callee); found {
		if sdkHelperPkg(e.Pkg) {
			// options.Find().SetLimit(…), bson, types: values that describe a
			// request, not the client that sends it.
			return sdk.Lib{}, false, false
		}
		lib, ok = sdk.Lookup(e.Pkg)
		return lib, false, ok
	}
	root := c.Callee
	if i := strings.IndexAny(root, ".("); i >= 0 {
		root = root[:i]
	}
	if imp := d.gt.Import(c.Path, root); imp != "" {
		// Only when no local shadows the package name.
		if ts := d.gt.Resolve(c.Path, fn.Name, fn.Class, root+".x"); len(ts) == 0 {
			lib, ok = sdk.Lookup(imp)
			return lib, true, ok
		}
	}
	return sdk.Lib{}, false, false
}

var (
	// Not operations: plumbing of a client, or reading a result already
	// fetched.
	sdkPlumbing = map[string]bool{
		"Close": true, "Ping": true, "Err": true, "Error": true, "Result": true, "Val": true, "Scan": true, "Next": true, "TryNext": true,
		"Decode": true, "All": true, "Bytes": true, "Int": true, "Int64": true, "Uint64": true, "Float64": true, "Bool": true, "Text": true,
		"String": true, "Options": true, "Context": true, "WithContext": true, "WithTimeout": true, "Disconnect": true, "Connect": true,
		"Database": true, "Collection": true, "Pipeline": true, "TxPipeline": true, "Pipelined": true, "Channel": true, "Receive": true,
		"ReceiveMessage": true, "ID": true, "Name": true, "AddHook": true, "Use": true, "Raw": true, "Current": true, "Slice": true,
		"StringMap": true, "Time": true, "Args": true, "SetErr": true, "SetVal": true, "Unwrap": true, "Is": true, "As": true,
		"RemainingBatchLength": true, "Body": true, "Read": true, "Bucket": true, "Object": true, "Objects": true, "Attrs": true,
		"NewReader": true, "NewWriter": true, "Indexes": true, "Session": true, "StartSession": true, "EndSession": true,
		"NumberSessionsInProgress": true, "Timeout": true, "Lookup": true, "Len": true, "Keys": false,
	}
	sdkWriteRe = regexp.MustCompile(`^(?:[HZSLRXP]|JSON|PF|Geo|M|Get)?(?:Set|Del|Unlink|Incr|Decr|Push|Pop|Add|Rem|Expire|Persist|Rename|Put|Insert|Update|Upsert|Delete|Replace|Upload|Create|Remove|Copy|Bulk|Index|Write|Drop|Append|Flush|Publish|Abort|Complete|Restore|Trim|Move|Store|Save)|^FindOneAnd|^Txn?$`)
	sdkCtorRe  = regexp.MustCompile(`^(?:New|With|Must|Default|Parse|Is|Set[A-Z]|Load|From|Dial|Open|Connect|Register|Bool|String|Int|Float|Time|Ptr|To[A-Z])`)
)

var (
	sdkConnectRe = regexp.MustCompile(`^(?:New(?:Client|FromConfig|ClusterClient|FailoverClient|UniversalClient|Pool|Session|WithClient|WithCredentials|Core|TypedClient|DefaultClient)?|Open|Connect|Dial|DialURL|DialContext)$`)
	sdkBuilderRe = regexp.MustCompile(`^(?:Add|Append|Build|Marshal|Unmarshal|Validate|Get[A-Z]\w*Param|Encode|Format)|Auth$`)
)

// sdkHelperPkg reports whether an import is a helper package of an SDK
// (request builders, models), not its client.
func sdkHelperPkg(imp string) bool {
	for _, seg := range strings.Split(imp, "/") {
		switch seg {
		case "helpers", "types", "models", "model", "option", "options", "param", "params", "shared", "bson", "primitive",
			"readpref", "writeconcern", "readconcern", "credentials", "config", "expression", "attributevalue", "manager":
			return true
		}
	}
	return false
}

func rootOf(callee string) string {
	if i := strings.IndexAny(callee, ".("); i >= 0 {
		return callee[:i]
	}
	return callee
}

// goSDKOut records a Go call on an SDK value as an outbound. It handles
// every category but SQL and brokers, which have their own detection (the
// SQL text, the topic); for those it only reports the library, so that the
// engine and the broker come from the type too.
func (d *detector) goSDKOut(c model.Call, recv string, ev model.Evidence) (handled bool, lib sdk.Lib) {
	lib, pkgCall, ok := d.goLib(c)
	if !ok {
		return false, sdk.Lib{}
	}
	switch lib.Cat {
	case sdk.CatSQL:
		if pkgCall {
			if k := goOpenedEngine(c, lib); k != "" {
				d.addOut(model.Outbound{Kind: model.OutDB, DB: k, Method: "connect", FromFunc: c.Func, Resolved: true, Evidence: ev})
				return true, lib
			}
		}
		return false, lib
	case sdk.CatQueue:
		// The value is a client of a broker by its declared type, whatever
		// the variable is called: the rules by name go first (they know
		// each library's way of naming the topic), then the method alone.
		if pkgCall || d.messagingOut(c, recv, ev) {
			return !pkgCall, lib
		}
		if goPublishNames[c.Name] {
			ts := d.topics(c)
			if len(ts) == 0 {
				ts = d.goNamed(c)
			}
			if len(ts) == 0 {
				ts = []string{""} // the code publishes; the name is not in it
			}
			for _, t := range ts {
				d.addOut(model.Outbound{Kind: model.OutProduce, Topic: t, Broker: lib.Kind, FromFunc: c.Func, Resolved: t != "", Evidence: ev})
			}
			return true, lib
		}
		return false, lib
	case sdk.CatDoc, sdk.CatKV, sdk.CatSearch, sdk.CatStorage:
		if pkgCall {
			// redis.NewClient(…), s3.NewFromConfig(…), mongo.Connect(…): the
			// service connects to it, even when the operations are written
			// in a library this repo only imports.
			if sdkConnectRe.MatchString(c.Name) && !strings.Contains(c.Callee, "(") {
				d.addOut(model.Outbound{Kind: model.OutDB, DB: lib.Kind, Method: "connect", FromFunc: c.Func, Resolved: true, Evidence: ev})
			}
			return true, lib
		}
		// The names the code gives: the database, the collection, the bucket.
		switch {
		case c.Name == "Database" && lib.Cat == sdk.CatDoc:
			if n := d.goNameArg(c); n != "" {
				d.addOut(model.Outbound{Kind: model.OutDB, DB: lib.Kind, Method: "connect", Store: n, FromFunc: c.Func, Resolved: true, Evidence: ev})
			}
			return true, lib
		case (c.Name == "Collection" || c.Name == "NewContainer") && lib.Cat == sdk.CatDoc:
			if n := d.goNameArg(c); n != "" {
				d.addOut(model.Outbound{Kind: model.OutDB, DB: lib.Kind, Method: c.Name, Tables: []string{n}, Access: "read", FromFunc: c.Func, Resolved: true, Evidence: ev})
			}
			return true, lib
		}
		if sdkPlumbing[c.Name] {
			return true, lib // an option, a cursor: not an access
		}
		if d.messagingOut(c, recv, ev) {
			return true, lib // Redis used as a broker: Publish, XAdd
		}
		access := "read"
		if sdkWriteRe.MatchString(c.Name) {
			access = "write"
		}
		o := model.Outbound{Kind: model.OutDB, DB: lib.Kind, Method: c.Name, Access: access, FromFunc: c.Func, Resolved: true, Evidence: ev}
		if lib.Cat == sdk.CatStorage {
			o.Store = d.goBucket(c)
		}
		d.addOut(o)
		return true, lib
	case sdk.CatMail, sdk.CatAPI:
		if sdkPlumbing[c.Name] || sdkCtorRe.MatchString(c.Name) || sdkBuilderRe.MatchString(c.Name) || sdkHelperPkg(d.gt.Import(c.Path, rootOf(c.Callee))) {
			return true, lib // building the request is not sending it
		}
		d.addOut(model.Outbound{Kind: model.OutHTTP, System: lib.Kind, Host: lib.Host, Op: sdkOp(c), FromFunc: c.Func, Resolved: true, Evidence: ev})
		return true, lib
	}
	return false, lib
}

var (
	bucketFieldRe = regexp.MustCompile(`\b(?:Bucket|BucketName|Container|ContainerName)\s*:\s*(?:\w+\.(?:String|ToPtr|Ptr)\()?\s*(?:"([^"]+)"|([A-Za-z_][\w.]*))`)
	storeNameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,100}$`)
)

// goValueName is the single name a Go expression holds: what the code
// assigns to it, or the value the repo's configuration (else the code's
// default) gives the environment variable it is read from.
func (d *detector) goValueName(c model.Call, expr string) string {
	if d.gt == nil {
		d.gt = gotypes.Build(d.in.Sources)
	}
	fn := d.funcs[c.Func]
	name := ""
	for _, v := range d.gt.Values(c.Path, fn.Name, fn.Class, expr) {
		t := v.Lit
		if v.Env != "" {
			if cv := strings.Trim(strings.TrimSpace(d.in.Config.Env[v.Env]), `"'`); cv != "" {
				t = cv
			}
			t += v.Suffix
		}
		if !storeNameRe.MatchString(t) {
			continue
		}
		if name != "" && name != t {
			return ""
		}
		name = t
	}
	return name
}

// goNameArg is the name passed as the first argument of «Database(name)» or
// «Collection(name)».
func (d *detector) goNameArg(c model.Call) string {
	if len(c.Args) == 0 {
		return ""
	}
	a := c.Args[0]
	if a.Kind == "string" {
		if v, ok := d.res.Arg(a, c.Func); ok && storeNameRe.MatchString(v) {
			return v
		}
		return ""
	}
	if identRe.MatchString(a.Value) {
		return d.goValueName(c, a.Value)
	}
	return ""
}

// goBucket is the bucket or container an object-storage call names in its
// input («&s3.PutObjectInput{Bucket: aws.String(cfg.Bucket)}»).
func (d *detector) goBucket(c model.Call) string {
	for _, a := range c.Args {
		m := bucketFieldRe.FindStringSubmatch(a.Value)
		if m == nil {
			continue
		}
		if m[1] != "" {
			return m[1]
		}
		return d.goValueName(c, m[2])
	}
	return ""
}

// goPublishNames are the methods that send a message in the Go clients of
// the catalog's brokers (kafka-go, sarama, confluent, amqp091, NATS,
// Pub/Sub, SQS, SNS, Service Bus, MQTT).
var goPublishNames = map[string]bool{"WriteMessages": true, "SendMessage": true, "SendMessages": true, "SendMessageBatch": true, "Produce": true,
	"Publish": true, "PublishWithContext": true, "PublishMsg": true, "PublishAsync": true, "PublishBatch": true, "Request": true, "RequestWithContext": true}

// goMethodValues records the SDK operations a call hands over as values:
// «vm.Set("redis_hset", redisClient.HSet)» gives the script engine the
// service's Redis client, so whatever runs there reaches Redis through this
// service. Only a method of a value whose declared type is an SDK client
// counts («redisClient» is a *redis.Client), never a field of a result.
func (d *detector) goMethodValues(c model.Call, ev model.Evidence) {
	if !strings.HasSuffix(c.Path, ".go") {
		return
	}
	for _, a := range c.Args {
		if a.Kind != "ident" || !identRe.MatchString(a.Value) || strings.Count(a.Value, ".") == 0 {
			continue
		}
		name := lastSeg(a.Value)
		if name == "" || name[0] < 'A' || name[0] > 'Z' || sdkPlumbing[name] {
			continue
		}
		if d.gt == nil {
			d.gt = gotypes.Build(d.in.Sources)
		}
		fn := d.funcs[c.Func]
		e, ok := d.gt.ExtType(c.Path, fn.Name, fn.Class, a.Value)
		if !ok || e.Type == "" {
			continue
		}
		if lib, ok := sdk.Lookup(e.Pkg); !ok || !lib.Store() {
			continue
		}
		d.goSDKOut(model.Call{Path: c.Path, Line: c.Line, Func: c.Func, Callee: a.Value, Name: name}, receiverOf(a.Value), ev)
	}
}

// sdkOp names an SDK call the way the code writes it, without the variable:
// «client.Messages.Create» → Messages.Create.
func sdkOp(c model.Call) string {
	callee := c.Callee
	if i := strings.IndexByte(callee, '('); i >= 0 {
		return c.Name
	}
	parts := strings.Split(callee, ".")
	if len(parts) > 2 {
		parts = parts[len(parts)-2:]
		if parts[0] != "" && parts[0][0] >= 'A' && parts[0][0] <= 'Z' {
			return strings.Join(parts, ".")
		}
	}
	return c.Name
}

// sqlDriverNames are the names drivers register with database/sql.
var sqlDriverNames = map[string]string{
	"postgres": "postgres", "pgx": "postgres", "pgx/v5": "postgres", "cloudsqlpostgres": "postgres",
	"mysql": "mysql", "sqlite3": "sqlite", "sqlite": "sqlite", "sqlserver": "sqlserver", "mssql": "sqlserver", "azuresql": "sqlserver",
	"oracle": "oracle", "godror": "oracle", "oci8": "oracle", "clickhouse": "clickhouse",
}

var sqlOpenNames = map[string]bool{"Open": true, "OpenDB": true, "Connect": true, "ConnectContext": true, "MustConnect": true, "MustOpen": true,
	"New": true, "NewWithConfig": true, "ConnectConfig": true}

// goOpenedEngine is the engine a package-level call opens: the driver's own
// constructor (pgxpool.New, mysql.Open for GORM) or database/sql's Open with
// the driver named by a literal. "" when the call opens nothing or the
// driver comes from configuration.
func goOpenedEngine(c model.Call, lib sdk.Lib) string {
	if !sqlOpenNames[c.Name] || strings.Contains(c.Callee, "(") {
		return ""
	}
	if lib.Kind != "" {
		return lib.Kind
	}
	if len(c.Args) > 0 && c.Args[0].Kind == "string" {
		return sqlDriverNames[strings.ToLower(c.Args[0].Value)]
	}
	return ""
}

// goOpenedEngines lists the SQL engines the repo's Go code opens.
func (d *detector) goOpenedEngines() []string {
	var out []string
	seen := map[string]bool{}
	for _, c := range d.in.Facts.Calls {
		if !sqlOpenNames[c.Name] || !strings.HasSuffix(c.Path, ".go") {
			continue
		}
		if f, ok := d.funcs[c.Func]; ok && f.Test {
			continue
		}
		lib, pkgCall, ok := d.goLib(c)
		if !ok || !pkgCall || lib.Cat != sdk.CatSQL {
			continue
		}
		if k := goOpenedEngine(c, lib); k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

// goURL completes the URL of a Go HTTP call whose base is not a literal at
// the call: «s.apiURL + "/preapproval"», «endpoint», «c.base() + path». The
// base is read from what the code assigns to it; when every assignment that
// is a URL names the same host, that is the host of the call.
func (d *detector) goURL(c model.Call, arg model.Arg) (string, bool) {
	baseExpr, rest := arg.Value, ""
	if arg.Kind == "concat" && len(arg.Parts) > 0 {
		baseExpr = arg.Parts[0].Value
		tail := model.Arg{Kind: "concat", Parts: arg.Parts[1:]}
		rest, _ = d.res.Arg(tail, c.Func)
	} else if arg.Kind != "ident" && arg.Kind != "call" && arg.Kind != "other" {
		return "", false
	}
	if d.gt == nil {
		d.gt = gotypes.Build(d.in.Sources)
	}
	fn := d.funcs[c.Func]
	base, host, envRef := "", "", ""
	for _, val := range d.gt.Values(c.Path, fn.Name, fn.Class, baseExpr) {
		v := val.Lit
		if val.Env != "" {
			// Read from the environment: the value the repo's own
			// configuration gives the variable (.env.example, compose,
			// appsettings), else the default the code falls back to.
			if cv := strings.Trim(strings.TrimSpace(d.in.Config.Env[val.Env]), `"'`); strings.Contains(cv, "://") {
				v = cv
			}
			if envRef == "" {
				envRef = "${" + val.Env + "}" + val.Suffix
			}
			v = strings.TrimSuffix(v, "/") + val.Suffix
		}
		h, _, _ := SplitURL(v)
		if h == "" || !strings.Contains(v, "://") {
			continue
		}
		if host != "" && h != host {
			return "", false // the code points it at several hosts
		}
		if host == "" {
			base, host = v, h
		}
	}
	if host == "" {
		if envRef != "" {
			return envRef + rest, false // at least the variable that holds it
		}
		return "", false
	}
	if rest != "" && !strings.HasPrefix(rest, "/") && !strings.HasSuffix(base, "/") {
		rest = "/" + rest
	}
	return strings.TrimSuffix(base, "/") + rest, true
}

// ── C# ────────────────────────────────────────────────────────────────

// csKnownTypes are SDK types whose name says nothing about their package.
var csKnownTypes = map[string]string{
	"IDatabase": "StackExchange.Redis", "IConnectionMultiplexer": "StackExchange.Redis", "ConnectionMultiplexer": "StackExchange.Redis",
	"IDistributedCache": "Microsoft.Extensions.Caching.StackExchangeRedis", "IServer": "StackExchange.Redis", "ISubscriber": "StackExchange.Redis",
	"IProducer": "Confluent.Kafka", "IConsumer": "Confluent.Kafka", "IModel": "RabbitMQ.Client", "IChannel": "RabbitMQ.Client",
	"IElasticClient": "Nest", "ElasticClient": "Nest", "IAmazonS3": "Amazon.S3", "TransferUtility": "Amazon.S3",
	"Container": "Microsoft.Azure.Cosmos", "CosmosClient": "Microsoft.Azure.Cosmos",
}

var (
	camelWordRe  = regexp.MustCompile(`[A-Z][a-z0-9]+|[A-Z]+(?:[A-Z][a-z]|$)?`)
	csPlumbingRe = regexp.MustCompile(`^(?:Create$|Append$|Prepend$|Dispose|Close|ToString|Equals|GetHashCode|ConfigureAwait|Build|With[A-Z]|Create(?:Sender|Processor|Receiver|SessionProcessor|Client)|Get(?:Database|Collection|Container|Server|Subscriber|\w*Client|\w*Reference|\w*Handle)$|As[A-Z]|Start(?:Processing|Async$)|Stop)`)
)

var (
	csQueuePublishRe = regexp.MustCompile(`^(?:BasicPublish|Produce|SendMessages?|ScheduleMessages?|Publish|PublishMessage|SendBatch)$`)
	csQueueConsumeRe = regexp.MustCompile(`^(?:BasicConsume|Subscribe|ReceiveMessages?|QueueBind)$`)
	csQueueArgRe     = regexp.MustCompile(`(?i)^(exchange|routingKey|queue|topic|topicName|queueName|subject|queueOrTopicName)$`)
)

// csQueueNames reads the exchange, queue or topic a broker call names: its
// named arguments first, else its first string.
func (d *detector) csQueueNames(c model.Call) []string {
	var out []string
	add := func(a model.Arg) {
		if v, ok := d.res.Arg(a, c.Func); ok && v != "" && !strings.ContainsAny(v, " {}") && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	for _, a := range c.Args {
		if csQueueArgRe.MatchString(a.Key) {
			add(a)
		}
	}
	if len(out) == 0 {
		for _, a := range c.Args {
			if a.Key == "" && (a.Kind == "string" || a.Kind == "ident") {
				add(a)
				break
			}
		}
	}
	return out
}

// csLib is the catalogued library a C# call's receiver belongs to. Roslyn
// resolves the types of the runtime fully (System.Net.Mail.SmtpClient); a
// type of a NuGet package is known only by its name, so its namespace is the
// one, among those the file imports, that the type's name belongs to
// («ServiceBusSender» with «using Azure.Messaging.ServiceBus»).
func csLib(recvFull, recv string, usings []string) (sdk.Lib, bool) {
	if i := strings.LastIndexByte(recvFull, '.'); i > 0 {
		// The type is resolved: its namespace decides, and nothing else.
		return sdk.Lookup(recvFull[:i])
	}
	if recv == "" {
		return sdk.Lib{}, false
	}
	if ns, ok := csKnownTypes[recv]; ok {
		for _, u := range usings {
			if u == ns || strings.HasPrefix(u, ns+".") || strings.HasPrefix(ns, u+".") {
				return sdk.Lookup(ns)
			}
		}
	}
	words := camelWordRe.FindAllString(strings.TrimPrefix(recv, "I"), -1)
	var found sdk.Lib
	n := 0
	for _, u := range usings {
		l, ok := sdk.Lookup(u)
		if !ok {
			continue
		}
		match := false
		for _, seg := range strings.Split(u, ".") {
			for _, w := range words {
				if len(w) >= 4 && (strings.HasPrefix(strings.ToLower(seg), strings.ToLower(w)) || strings.Contains(strings.ToLower(recv), strings.ToLower(seg)) && len(seg) >= 4) {
					match = true
				}
			}
		}
		if match && l != found {
			found = l
			n++
		}
	}
	return found, n == 1
}

// csNameArg is the store name a C# call passes at a position, when it is a
// literal or a constant the repo resolves.
func (d *detector) csNameArg(c model.Call, i int) string {
	if i >= len(c.Args) {
		return ""
	}
	if v, ok := d.res.Arg(c.Args[i], c.Func); ok && storeNameRe.MatchString(v) {
		return v
	}
	return ""
}

// csContainers gives the item operations of a C# document-store client the
// container they work on: when a file names exactly one container or
// collection of that store, every operation of the file on it is on that one.
// A file that names several leaves its operations without a name.
func (d *detector) csContainers() {
	type key struct{ path, db string }
	named := map[key]*model.Outbound{}
	several := map[key]bool{}
	for i := range d.out.Outbounds {
		o := &d.out.Outbounds[i]
		if o.Kind != model.OutDB || !strings.HasSuffix(o.Evidence.Path, ".cs") || (o.Method != "GetContainer" && o.Method != "GetCollection") || len(o.Tables) != 1 {
			continue
		}
		k := key{o.Evidence.Path, o.DB}
		if prev, ok := named[k]; ok && prev.Tables[0] != o.Tables[0] {
			several[k] = true
		}
		named[k] = o
	}
	for i := range d.out.Outbounds {
		o := &d.out.Outbounds[i]
		k := key{o.Evidence.Path, o.DB}
		src, ok := named[k]
		if !ok || several[k] || o.Kind != model.OutDB || len(o.Tables) != 0 || o.Method == "connect" {
			continue
		}
		o.Tables = []string{src.Tables[0]}
		if o.Store == "" {
			o.Store = src.Store
		}
	}
}

// csSDKOut is goSDKOut for C#, from the Roslyn index.
func (d *detector) csSDKOut(c model.Call, recv string, ev model.Evidence) (handled bool, lib sdk.Lib) {
	if d.in.CS == nil || !strings.HasSuffix(c.Path, ".cs") {
		return false, sdk.Lib{}
	}
	ci, ok := d.in.CS.Lookup(c.Path, c.Line, c.Name)
	if !ok || ci.RecvKind == "repo" {
		return false, sdk.Lib{}
	}
	lib, ok = csLib(ci.RecvFull, ci.Recv, ci.Usings)
	if !ok {
		return false, sdk.Lib{}
	}
	switch lib.Cat {
	case sdk.CatDoc, sdk.CatKV, sdk.CatSearch, sdk.CatStorage:
		// The names the code gives: the database and the container or
		// collection («client.GetContainer("shopdb", "orders")»,
		// «db.GetCollection<Order>("orders")»).
		if lib.Cat == sdk.CatDoc {
			switch c.Name {
			case "GetDatabase":
				if n := d.csNameArg(c, 0); n != "" {
					d.addOut(model.Outbound{Kind: model.OutDB, DB: lib.Kind, Method: "connect", Store: n, FromFunc: c.Func, Resolved: true, Evidence: ev})
				}
				return true, lib
			case "GetContainer":
				if n := d.csNameArg(c, 1); n != "" {
					d.addOut(model.Outbound{Kind: model.OutDB, DB: lib.Kind, Method: c.Name, Store: d.csNameArg(c, 0), Tables: []string{n}, Access: "read", FromFunc: c.Func, Resolved: true, Evidence: ev})
				}
				return true, lib
			case "GetCollection":
				if n := d.csNameArg(c, 0); n != "" {
					d.addOut(model.Outbound{Kind: model.OutDB, DB: lib.Kind, Method: c.Name, Tables: []string{n}, Access: "read", FromFunc: c.Func, Resolved: true, Evidence: ev})
				}
				return true, lib
			}
		}
		if csPlumbingRe.MatchString(c.Name) {
			return true, lib
		}
		if d.messagingOut(c, recv, ev) {
			return true, lib
		}
		access := "read"
		if sdkWriteRe.MatchString(strings.TrimPrefix(strings.TrimPrefix(c.Name, "String"), "Key")) {
			access = "write"
		}
		d.addOut(model.Outbound{Kind: model.OutDB, DB: lib.Kind, Method: c.Name, Access: access, FromFunc: c.Func, Resolved: true, Evidence: ev})
		return true, lib
	case sdk.CatQueue:
		// The broker's own client, by its type: channel.BasicPublishAsync(
		// exchange: "orders", …), producer.ProduceAsync("orders", …),
		// sender.SendMessageAsync(…), channel.BasicConsumeAsync(queue: "q", …).
		name := strings.TrimSuffix(c.Name, "Async")
		pub, con := csQueuePublishRe.MatchString(name), csQueueConsumeRe.MatchString(name)
		if !pub && !con {
			return false, lib
		}
		if d.csBusFile(c.Path) {
			return true, lib // the repo's bus: drawn message by message (csevents.go)
		}
		topics := d.csQueueNames(c)
		if pub {
			if len(topics) == 0 {
				d.addOut(model.Outbound{Kind: model.OutProduce, Broker: lib.Kind, FromFunc: c.Func, Evidence: ev})
			}
			for _, t := range topics {
				d.addOut(model.Outbound{Kind: model.OutProduce, Topic: t, Broker: lib.Kind, FromFunc: c.Func, Resolved: true, Evidence: ev})
			}
			return true, lib
		}
		for _, t := range topics {
			h, hf := d.consumerHandler(c)
			d.addEntry(model.Entry{Kind: model.EntryConsumer, Topic: t, Broker: lib.Kind, Handler: h, HandlerFunc: hf, Evidence: ev})
		}
		return len(topics) > 0, lib
	case sdk.CatMail, sdk.CatAPI:
		if csPlumbingRe.MatchString(c.Name) || sdkBuilderRe.MatchString(c.Name) {
			return true, lib
		}
		d.addOut(model.Outbound{Kind: model.OutHTTP, System: lib.Kind, Host: lib.Host, Op: c.Name, FromFunc: c.Func, Resolved: true, Evidence: ev})
		return true, lib
	}
	return false, lib
}
