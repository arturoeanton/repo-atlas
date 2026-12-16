package com.acme.invoices.config;

import org.springframework.context.annotation.Configuration;

@Configuration
public class KafkaConfig {

    public static final String INVOICE_ISSUED = "factura.emitida";
    public static final String INVOICE_VOIDED = "factura.anulada";

    // NOTE: sin topic de DLQ; los consumidores definen su propia política de reintentos.
}
