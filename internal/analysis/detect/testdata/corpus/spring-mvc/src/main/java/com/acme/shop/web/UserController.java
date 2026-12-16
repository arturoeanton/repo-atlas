package com.acme.shop.web;

import com.acme.shop.api.UserApi;
import com.acme.shop.domain.User;
import com.acme.shop.service.UserService;
import org.springframework.web.bind.annotation.RestController;

@RestController
public class UserController implements UserApi {
    private final UserService userService;

    public UserController(UserService userService) {
        this.userService = userService;
    }

    @Override
    public User getUser(Long id) {
        return userService.findById(id);
    }

    @Override
    public User createUser(User user) {
        return userService.create(user);
    }
}
