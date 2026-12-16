package com.acme.web;

import java.io.File;
import java.nio.file.Files;
import java.nio.file.Path;
import java.security.MessageDigest;
import java.util.Random;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.web.bind.annotation.*;

@RestController
@RequestMapping("/reports")
public class ReportController {
    private final JdbcTemplate jdbc;
    private static final Path BASE = Path.of("/srv/reports");

    public ReportController(JdbcTemplate jdbc) {
        this.jdbc = jdbc;
    }

    @GetMapping("/{id}")
    public Object get(@PathVariable String id) {
        return jdbc.queryForList("SELECT * FROM reports WHERE id = ?", id);
    }

    @DeleteMapping("/{id}")
    public void delete(@PathVariable String id) {
        jdbc.update("DELETE FROM reports WHERE id = '" + id + "'"); // want: sql-injection
    }

    @GetMapping("/file")
    public byte[] file(@RequestParam String name) throws Exception {
        Path p = BASE.resolve(name).normalize();
        if (!p.startsWith(BASE)) {
            throw new IllegalArgumentException("outside");
        }
        return Files.readAllBytes(p);
    }

    @GetMapping("/raw")
    public byte[] raw(@RequestParam String name) throws Exception {
        return Files.readAllBytes(new File("/srv/reports/" + name).toPath()); // want: path-traversal
    }

    @PostMapping("/run")
    public void run(@RequestParam String host) throws Exception {
        Runtime.getRuntime().exec("ping -c 1 " + host); // want: command-injection
    }

    static String etag(byte[] body) throws Exception {
        return new java.math.BigInteger(1, MessageDigest.getInstance("MD5").digest(body)).toString(16);
    }

    static String resetToken() {
        return Long.toString(new Random().nextLong()); // want: insecure-random
    }
}
