package com.acme.shop.domain;

import jakarta.persistence.*;
import java.io.Serializable;
import java.math.BigDecimal;

@Entity
class Product {
    @Id
    @GeneratedValue
    private Long id;

    private String name;

    @Column(unique = true, nullable = false)
    private String sku;
}

@Entity
@Table(name = "employees")
class Employee {
    @Id
    private Long id;
    private String name;

    @ManyToOne
    @JoinColumn(name = "manager_id")
    private Employee manager;
}

@Embeddable
class OrderLineId implements Serializable {
    @Column(name = "order_id")
    private Long orderId;
    @Column(name = "line_no")
    private int lineNo;
}

@Entity
@Table(name = "order_lines")
class OrderLine {
    @EmbeddedId
    private OrderLineId id;

    private int quantity;

    @ManyToOne
    private Product product;
}

@Entity
@Table(name = "payments")
@Inheritance(strategy = InheritanceType.SINGLE_TABLE)
@DiscriminatorColumn(name = "kind")
abstract class Payment {
    @Id
    private Long id;
    private BigDecimal amount;
}

@Entity
@DiscriminatorValue("CARD")
class CardPayment extends Payment {
    @Column(name = "card_last4")
    private String cardLast4;
}
