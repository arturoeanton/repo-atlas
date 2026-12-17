package detect

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func grpcOuts(res Result) string {
	var out []string
	for _, o := range res.Outbounds {
		if o.Kind == model.OutGRPC {
			rpc := ""
			if o.RPC != "" {
				rpc = "/" + o.RPC
			}
			out = append(out, fmt.Sprintf("%s%s@%s:%d", o.Service, rpc, o.Evidence.Path, o.Evidence.Line))
		}
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

// A gRPC client whose stubs come from a package of another repo: there is
// no .proto here, and the generated module it is built from says what it is.
func TestGRPCStubsFromAnExternalPackage(t *testing.T) {
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"python module": {map[string]string{"app/client.py": "import grpc\nfrom acme_protos.order.v1 import order_pb2, order_pb2_grpc\n\nchannel = grpc.insecure_channel('orders:50051')\nstub = order_pb2_grpc.OrderServiceStub(channel)\n\ndef place():\n    return stub.PlaceOrder(order_pb2.PlaceOrderRequest())\n"},
			"OrderService/PlaceOrder@app/client.py:8 OrderService@app/client.py:5"},
		"python imported class": {map[string]string{"app/client.py": "import grpc\nfrom acme_protos.order.v1.order_pb2_grpc import OrderServiceStub\n\ndef client(channel):\n    return OrderServiceStub(channel)\n"},
			"OrderService@app/client.py:5"},
		"python aliased module": {map[string]string{"app/client.py": "import grpc\nimport acme_protos.order_pb2_grpc as orders\n\ndef client(channel):\n    return orders.OrderServiceStub(channel)\n"},
			"OrderService@app/client.py:5"},
		"python class that is not a stub": {map[string]string{"app/fake.py": "from tests.doubles import PaymentStub\n\ndef make():\n    return PaymentStub()\n"}, ""},
		"grpc-tools client": {map[string]string{"src/client.ts": "import { OrderServiceClient } from '@acme/protos/order/v1/order_grpc_pb'\nimport { credentials } from '@grpc/grpc-js'\n\nconst client = new OrderServiceClient(process.env.ORDERS_ADDR!, credentials.createInsecure())\n\nexport function place(req: unknown) {\n  return client.placeOrder(req, () => {})\n}\n"},
			"OrderService/PlaceOrder@src/client.ts:7 OrderService@src/client.ts:4"},
		"ts-proto client": {map[string]string{"src/client.ts": "import { PaymentClient } from '@acme/contracts/payment'\nimport * as grpc from '@grpc/grpc-js'\n\nexport const payments = new PaymentClient(addr, grpc.credentials.createInsecure())\n"},
			"Payment@src/client.ts:4"},
		"client kept in a field": {map[string]string{"app/svc.py": "from acme.pay_pb2_grpc import PaymentStub\n\nclass Pay:\n    def __init__(self, channel):\n        self.stub = PaymentStub(channel)\n\n    def charge(self, req):\n        self.stub.close()\n        return self.stub.Charge(req)\n"},
			"Payment/Charge@app/svc.py:9 Payment@app/svc.py:5"},
		"a client that is not gRPC": {map[string]string{"src/s3.ts": "import { S3Client } from '@aws-sdk/client-s3'\nimport { HttpClient } from './http'\n\nexport const s3 = new S3Client({ region: 'us-east-1' })\nexport const http = new HttpClient('https://x', { credentials: 'include' })\n"}, ""},
	} {
		if got := grpcOuts(runSrc(t, c.files)); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
