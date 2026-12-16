package com.acme.invoices.domain;

import static org.junit.jupiter.api.Assertions.assertEquals;

import org.junit.jupiter.api.Test;

class InvoiceStatusTest {

    @Test
    void startsAsDraft() {
        assertEquals(InvoiceStatus.DRAFT, new Invoice().getStatus());
    }

    @Test
    void canBeIssuedAndPaid() {
        Invoice invoice = new Invoice();
        invoice.setStatus(InvoiceStatus.VALIDATED);
        invoice.setStatus(InvoiceStatus.ISSUED);
        invoice.setStatus(InvoiceStatus.PAID);
        assertEquals(InvoiceStatus.PAID, invoice.getStatus());
    }

    @Test
    void canBeVoided() {
        Invoice invoice = new Invoice();
        invoice.setStatus(InvoiceStatus.VOIDED);
        assertEquals(InvoiceStatus.VOIDED, invoice.getStatus());
    }
}
