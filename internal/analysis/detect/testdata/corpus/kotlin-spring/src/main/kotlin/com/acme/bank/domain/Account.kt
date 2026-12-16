package com.acme.bank.domain

import jakarta.persistence.*

@Entity
@Table(name = "accounts")
class Account(
    @Id @GeneratedValue var id: Long? = null,
    var owner: String = "",
)
