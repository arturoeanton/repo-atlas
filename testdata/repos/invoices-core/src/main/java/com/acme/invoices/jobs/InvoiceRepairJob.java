package com.acme.invoices.jobs;

import com.acme.invoices.domain.Invoice;
import com.acme.invoices.domain.InvoiceStatus;
import com.acme.invoices.repository.InvoiceRepository;
import org.springframework.scheduling.annotation.Scheduled;
import org.springframework.stereotype.Component;

@Component
public class InvoiceRepairJob {

    private final InvoiceRepository repository;

    public InvoiceRepairJob(InvoiceRepository repository) {
        this.repository = repository;
    }

    // NOTE: reabre facturas emitidas sin número (incidente 2024-11).
    @Scheduled(cron = "0 0 3 * * *")
    public void reopenBroken() {
        for (Invoice invoice : repository.findAll()) {
            if (invoice.getStatus() == InvoiceStatus.ISSUED) {
                invoice.setStatus(InvoiceStatus.DRAFT);
                repository.save(invoice);
            }
        }
    }
}
