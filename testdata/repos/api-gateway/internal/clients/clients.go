package clients

import (
	"github.com/acme/shared-contracts/gen/go/invoicespb"
	"github.com/acme/shared-contracts/gen/go/paymentspb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// NewInvoices abre el canal gRPC hacia invoices-core.
func NewInvoices(addr string) (invoicespb.InvoiceServiceClient, error) {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	return invoicespb.NewInvoiceServiceClient(conn), nil
}

// NewPayments abre el canal gRPC hacia billing-service.
func NewPayments(addr string) (paymentspb.PaymentServiceClient, error) {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	return paymentspb.NewPaymentServiceClient(conn), nil
}
