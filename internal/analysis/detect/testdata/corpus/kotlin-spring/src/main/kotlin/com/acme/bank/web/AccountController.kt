package com.acme.bank.web

import com.acme.bank.domain.Account
import com.acme.bank.service.AccountService
import org.springframework.web.bind.annotation.*

@RestController
@RequestMapping("/api/accounts")
class AccountController(private val service: AccountService) {

    @GetMapping("/{id}")
    fun get(@PathVariable id: Long): Account = service.find(id)

    @PostMapping
    fun create(@RequestBody account: Account): Account {
        return service.open(account)
    }

    @DeleteMapping("/{id}")
    fun close(@PathVariable id: Long) {
        service.close(id)
    }
}
