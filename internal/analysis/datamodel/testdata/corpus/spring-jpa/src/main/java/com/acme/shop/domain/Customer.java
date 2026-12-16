package com.acme.shop.domain;

import jakarta.persistence.*;
import java.util.ArrayList;
import java.util.List;

@Entity
@Table(name = "customers", schema = "sales")
public class Customer extends BaseEntity {

    @Column(nullable = false, unique = true, length = 320)
    private String email;

    @Column(name = "full_name")
    private String fullName;

    // bcrypt hash, never the raw password
    @Column(name = "password_hash", nullable = false)
    private String passwordHash;

    private boolean phoneVerified;

    @Embedded
    private Address address;

    @OneToMany(mappedBy = "customer", cascade = CascadeType.ALL)
    private List<PurchaseOrder> orders = new ArrayList<>();

    @Transient
    private String displayLabel;

    public String getEmail() { return email; }
}
