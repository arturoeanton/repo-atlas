package com.acme.shop.web;

import org.springframework.web.bind.annotation.*;

@RestController
@RequestMapping("${api.prefix}/reports")
public class ReportController {
    @GetMapping("/daily")
    public String daily() {
        return "ok";
    }

    @RequestMapping("/export")
    public String export() {
        return "csv";
    }
}
