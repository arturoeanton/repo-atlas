package com.acme.shop.api;

import com.acme.shop.domain.User;
import org.springframework.web.bind.annotation.*;

@RequestMapping("/api/users")
public interface UserApi {
    @GetMapping("/{id}")
    User getUser(@PathVariable("id") Long id);

    @PostMapping
    User createUser(@RequestBody User user);
}
