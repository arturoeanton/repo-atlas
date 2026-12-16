package com.acme.invoices.repository;

import com.acme.invoices.domain.Invoice;
import org.springframework.data.jpa.repository.JpaRepository;

public interface InvoiceRepository extends JpaRepository<Invoice, String> {
    long countByCustomerId(String customerId);
}
