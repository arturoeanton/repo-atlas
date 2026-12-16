package com.acme.invoices.grpc;

import com.acme.contracts.invoices.InvoiceServiceGrpc;
import com.acme.contracts.invoices.CreateInvoiceRequest;
import com.acme.contracts.invoices.VoidInvoiceRequest;
import com.acme.invoices.domain.Invoice;
import com.acme.invoices.service.InvoiceService;
import io.grpc.stub.StreamObserver;
import net.devh.boot.grpc.server.service.GrpcService;

@GrpcService
public class InvoiceGrpcService extends InvoiceServiceGrpc.InvoiceServiceImplBase {

    private final InvoiceService invoiceService;

    public InvoiceGrpcService(InvoiceService invoiceService) {
        this.invoiceService = invoiceService;
    }

    @Override
    public void createInvoice(CreateInvoiceRequest request, StreamObserver<com.acme.contracts.invoices.Invoice> responseObserver) {
        Invoice invoice = new Invoice();
        Invoice issued = invoiceService.issue(invoice);
        responseObserver.onNext(toProto(issued));
        responseObserver.onCompleted();
    }

    @Override
    public void voidInvoice(VoidInvoiceRequest request, StreamObserver<com.acme.contracts.invoices.Invoice> responseObserver) {
        Invoice invoice = new Invoice();
        Invoice voided = invoiceService.voidInvoice(invoice);
        responseObserver.onNext(toProto(voided));
        responseObserver.onCompleted();
    }

    private com.acme.contracts.invoices.Invoice toProto(Invoice invoice) {
        return com.acme.contracts.invoices.Invoice.newBuilder().setId(invoice.getId()).build();
    }
}
