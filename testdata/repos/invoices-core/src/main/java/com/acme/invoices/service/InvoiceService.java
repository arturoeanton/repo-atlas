package com.acme.invoices.service;

import com.acme.invoices.config.KafkaConfig;
import com.acme.invoices.domain.Invoice;
import com.acme.invoices.domain.InvoiceStatus;
import com.acme.invoices.repository.InvoiceRepository;
import org.springframework.kafka.core.KafkaTemplate;
import org.springframework.stereotype.Service;
import org.springframework.transaction.annotation.Transactional;

@Service
public class InvoiceService {

    private final InvoiceRepository repository;
    private final KafkaTemplate<String, Object> kafkaTemplate;
    private final TaxCalculator taxCalculator;

    public InvoiceService(InvoiceRepository repository, KafkaTemplate<String, Object> kafkaTemplate, TaxCalculator taxCalculator) {
        this.repository = repository;
        this.kafkaTemplate = kafkaTemplate;
        this.taxCalculator = taxCalculator;
    }

    public Invoice validate(Invoice invoice) {
        if (invoice.getStatus() != InvoiceStatus.DRAFT) {
            throw new IllegalStateException("solo se valida un borrador");
        }
        if (invoice.getTotalCents() <= 0) {
            invoice.setStatus(InvoiceStatus.REJECTED);
            return invoice;
        }
        invoice.setStatus(InvoiceStatus.VALIDATED);
        return invoice;
    }

    public Invoice reject(Invoice invoice) {
        if (invoice.getStatus() == InvoiceStatus.VALIDATED) {
            invoice.setStatus(InvoiceStatus.REJECTED);
        }
        return invoice;
    }

    public Invoice correct(Invoice invoice) {
        if (invoice.getStatus() == InvoiceStatus.REJECTED) {
            invoice.setStatus(InvoiceStatus.DRAFT);
        }
        return invoice;
    }

    @Transactional
    public Invoice issue(Invoice invoice) {
        validate(invoice);
        if (invoice.getStatus() == InvoiceStatus.VALIDATED) {
            long vat = taxCalculator.vatCents(invoice, "CO");
            invoice.setNumber("F-" + vat);
            invoice.setStatus(InvoiceStatus.ISSUED);
            repository.save(invoice);
            kafkaTemplate.send(KafkaConfig.INVOICE_ISSUED, invoice.getId(), invoice);
        }
        return invoice;
    }

    public Invoice markPaid(Invoice invoice) {
        if (invoice.getStatus() == InvoiceStatus.ISSUED) {
            invoice.setStatus(InvoiceStatus.PAID);
            repository.save(invoice);
        }
        return invoice;
    }

    @Transactional
    public Invoice voidInvoice(Invoice invoice) {
        if (invoice.getStatus() == InvoiceStatus.ISSUED) {
            invoice.setStatus(InvoiceStatus.VOIDED);
            repository.save(invoice);
            kafkaTemplate.send(KafkaConfig.INVOICE_VOIDED, invoice.getId(), invoice);
        }
        return invoice;
    }
}
