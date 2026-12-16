package com.acme.invoices.service;

import com.acme.invoices.domain.Invoice;
import org.springframework.stereotype.Component;

@Component
public class TaxCalculator {

    public long vatCents(Invoice invoice, String country) {
        long total = invoice.getTotalCents();
        if (country == null) {
            throw new IllegalArgumentException("país requerido");
        }
        switch (country) {
            case "CO":
                return total * 19 / 100;
            case "MX":
                return total * 16 / 100;
            default:
                if (total > 1_000_000 && country.startsWith("E")) {
                    return total * 21 / 100;
                }
                return 0;
        }
    }
}
