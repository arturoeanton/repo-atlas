package com.acme.invoices.domain;

import jakarta.persistence.Entity;
import jakarta.persistence.Id;
import jakarta.persistence.Table;

@Entity
@Table(name = "invoices")
public class Invoice {
    @Id
    private String id;
    private String number;
    private String customerId;
    private long totalCents;
    private InvoiceStatus status = InvoiceStatus.DRAFT;

    public String getId() { return id; }
    public String getCustomerId() { return customerId; }
    public long getTotalCents() { return totalCents; }
    public InvoiceStatus getStatus() { return status; }
    public void setStatus(InvoiceStatus status) { this.status = status; }
    public void setNumber(String number) { this.number = number; }
}
