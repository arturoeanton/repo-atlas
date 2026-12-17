package detect

import (
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

var (
	// the module protoc writes the Python stubs in
	pyGrpcModuleRe = regexp.MustCompile(`(?:^|\.)\w+_pb2_grpc$`)
	// the modules the gRPC generators of JS/TS write a client in:
	// grpc-tools (_grpc_pb), grpc-web (_grpc_web_pb, …ServiceClientPb)
	jsGrpcModuleRe = regexp.MustCompile(`(?:_grpc_pb|_grpc_web_pb|ServiceClientPb|\.grpc-client)(?:\.js|\.ts)?$`)
	jsClientNameRe = regexp.MustCompile(`^(\w+?)Client$`)
)

// stubModules maps, per file, a name the file imports to the module it
// comes from: «OrderServiceStub» → «acme_protos.order_pb2_grpc».
func (d *detector) stubModules() map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, im := range d.in.Facts.Imports {
		for _, n := range im.Names {
			if i := strings.Index(n, " as "); i >= 0 {
				n = n[i+4:]
			}
			if out[im.Path] == nil {
				out[im.Path] = map[string]string{}
			}
			mod := im.Module
			if i := strings.Index(mod, " as "); i >= 0 {
				mod = mod[:i] // Python: «import a.b as c» keeps the alias in the module
			}
			out[im.Path][strings.TrimSpace(n)] = mod
		}
	}
	return out
}

// externalStub is the gRPC service of a client built from generated code
// that is not in the repo: the stubs come from a package of another repo
// (its contracts, published as a module), so there is no .proto here to
// find the service in. What says it is a gRPC client is the generated
// module the class is imported from, not its name alone.
//
//	stub = order_pb2_grpc.OrderServiceStub(channel)           # Python
//	from acme.order_pb2_grpc import OrderServiceStub
//	new OrderServiceClient(addr, credentials.createInsecure()) // from '…_grpc_pb'
func (d *detector) externalStub(c model.Call, mods map[string]map[string]string) string {
	from := mods[c.Path]
	root := c.Callee
	if i := strings.Index(root, "."); i >= 0 {
		root = root[:i]
	}
	switch {
	case strings.HasSuffix(c.Path, ".py"):
		m := pyStubRe.FindStringSubmatch(c.Name)
		if m == nil {
			return ""
		}
		// order_pb2_grpc.OrderServiceStub(…): the module itself, or an alias of it
		if root != c.Name && (strings.HasSuffix(root, "_pb2_grpc") || pyGrpcModuleRe.MatchString(from[root])) {
			return m[1]
		}
		if root == c.Name && pyGrpcModuleRe.MatchString(from[c.Name]) {
			return m[1]
		}
	case c.New && isJSPath(c.Path):
		m := jsClientNameRe.FindStringSubmatch(c.Name)
		if m == nil || isGRPCInfra(m[1]) {
			return ""
		}
		if jsGrpcModuleRe.MatchString(from[root]) {
			return m[1]
		}
		// ts-proto and @grpc/proto-loader clients: built with the address
		// and the channel credentials of @grpc/grpc-js
		if from[root] != "" && d.importsPrefix(c.Path, "@grpc/grpc-js") && len(c.Args) >= 2 && strings.Contains(strings.ToLower(c.Args[1].Value), "credentials") {
			return m[1]
		}
	}
	return ""
}

// noteStub remembers the variable an external stub is kept in.
func (d *detector) noteStub(c model.Call, svc string) {
	v := strings.TrimPrefix(strings.TrimPrefix(c.Assign, "self."), "this.")
	if v == "" || strings.ContainsAny(v, ".[( ") {
		return
	}
	if d.extStubs == nil {
		d.extStubs = map[string]map[string]string{}
	}
	if d.extStubs[c.Path] == nil {
		d.extStubs[c.Path] = map[string]string{}
	}
	d.extStubs[c.Path][v] = svc
}

// externalStubCalls are the calls made through those variables: with no
// .proto in the repo, the method called on the client is the RPC.
//
//	stub = order_pb2_grpc.OrderServiceStub(channel)
//	stub.PlaceOrder(request)            -> OrderService/PlaceOrder
func (d *detector) externalStubCalls() {
	if len(d.extStubs) == 0 {
		return
	}
	for _, c := range d.in.Facts.Calls {
		vars := d.extStubs[c.Path]
		if vars == nil || c.New || !strings.Contains(c.Callee, ".") {
			continue
		}
		if f, ok := d.funcs[c.Func]; ok && f.Test {
			continue
		}
		recv := strings.TrimPrefix(strings.TrimPrefix(receiverOf(c.Callee), "self."), "this.")
		svc := vars[recv]
		if svc == "" || len(d.in.Protos[svc]) > 0 || stubOwnMethod[c.Name] || c.Name == "" {
			continue
		}
		// grpc-js clients name the method in lowerCamel: the RPC is PlaceOrder
		rpc := strings.ToUpper(c.Name[:1]) + c.Name[1:]
		d.addOut(model.Outbound{Kind: model.OutGRPC, Service: svc, RPC: rpc, FromFunc: c.Func, Resolved: true, Evidence: d.ev(c.Path, c.Line)})
	}
}

// stubOwnMethod are methods of the client object itself, not RPCs.
var stubOwnMethod = map[string]bool{"close": true, "Close": true, "waitForReady": true, "getChannel": true, "with_call": true, "future": true,
	"then": true, "catch": true, "on": true, "bind": true}
