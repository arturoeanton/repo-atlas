package com.acme.shop.web;

import org.springframework.web.bind.annotation.*;

@RestController
public class TestController {
    @GetMapping("/test-only")
    public String t() { return "x"; }
}
