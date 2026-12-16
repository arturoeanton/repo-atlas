-- Esquema inicial de invoices-core (Flyway).

CREATE TABLE customers (
    id          VARCHAR(36)  PRIMARY KEY,
    legal_name  VARCHAR(200) NOT NULL,
    email       VARCHAR(255) NOT NULL UNIQUE,
    tax_id      VARCHAR(20)  NOT NULL,
    phone       VARCHAR(32),
    created_at  TIMESTAMP    NOT NULL DEFAULT now()
);

CREATE TABLE invoices (
    id           VARCHAR(36) NOT NULL,
    number       VARCHAR(32) NOT NULL UNIQUE,
    customer_id  VARCHAR(36) NOT NULL REFERENCES customers (id),
    total_cents  BIGINT      NOT NULL,
    days_late    INTEGER     NOT NULL DEFAULT 0,
    status       VARCHAR(16) NOT NULL,
    CONSTRAINT pk_invoices PRIMARY KEY (id)
);

CREATE TABLE invoice_lines (
    id           BIGSERIAL    PRIMARY KEY,
    invoice_id   VARCHAR(36)  NOT NULL,
    description  VARCHAR(200) NOT NULL,
    quantity     INTEGER      NOT NULL,
    unit_cents   BIGINT       NOT NULL,
    CONSTRAINT fk_lines_invoice FOREIGN KEY (invoice_id) REFERENCES invoices (id) ON DELETE CASCADE
);

-- Historial de estados de cada factura.
CREATE TABLE invoice_status_history (
    invoice_id   VARCHAR(36) NOT NULL REFERENCES invoices (id),
    status       VARCHAR(16) NOT NULL,
    changed_at   TIMESTAMP   NOT NULL DEFAULT now()
);
