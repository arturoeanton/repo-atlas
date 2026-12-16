package com.acme.shop.service;

import com.acme.shop.domain.Customer;
import com.acme.shop.repo.CustomerRepository;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.stereotype.Service;

@Service
public class OrderService {
    private final CustomerRepository customerRepository;
    private final JdbcTemplate jdbcTemplate;

    public OrderService(CustomerRepository customerRepository, JdbcTemplate jdbcTemplate) {
        this.customerRepository = customerRepository;
        this.jdbcTemplate = jdbcTemplate;
    }

    public Customer register(Customer c) {
        // SELECT * FROM ghost_table -- a comment, not a query
        return customerRepository.save(c);
    }

    public void purge(String id) {
        jdbcTemplate.update("DELETE FROM purchase_orders WHERE id = " + id);
    }

    public int countLines() {
        return jdbcTemplate.queryForObject("SELECT count(*) FROM order_lines", Integer.class);
    }
}
