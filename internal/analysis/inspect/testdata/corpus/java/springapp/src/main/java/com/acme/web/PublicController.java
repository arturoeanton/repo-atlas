package com.acme.web;

import org.springframework.web.bind.annotation.*;

@RestController
@RequestMapping("/public")
public class PublicController {
    @GetMapping("/info")
    public String info() {
        return "ok";
    }
}
