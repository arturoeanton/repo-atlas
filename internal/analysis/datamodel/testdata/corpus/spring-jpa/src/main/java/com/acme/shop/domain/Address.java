package com.acme.shop.domain;

import jakarta.persistence.Embeddable;
import jakarta.persistence.Column;

@Embeddable
public class Address {
    private String street;
    private String city;
    @Column(name = "zip")
    private String zipCode;
}
