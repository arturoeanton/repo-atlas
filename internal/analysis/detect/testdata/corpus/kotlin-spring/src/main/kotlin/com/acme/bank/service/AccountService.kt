package com.acme.bank.service

import com.acme.bank.domain.Account
import com.acme.bank.repo.AccountRepository
import org.springframework.stereotype.Service

@Service
class AccountService(private val accountRepository: AccountRepository) {
    fun find(id: Long): Account = accountRepository.findById(id).orElseThrow()

    fun open(account: Account): Account = accountRepository.save(account)

    fun close(id: Long) {
        accountRepository.deleteById(id)
    }
}
