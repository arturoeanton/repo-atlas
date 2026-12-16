package com.acme.shop.web;

import java.util.List;
import org.springframework.web.bind.annotation.*;

public abstract class BaseCrudController<T> {
    protected abstract List<T> all();
    protected abstract T one(Long id);

    @GetMapping
    public List<T> list() {
        return all();
    }

    @GetMapping("/{id}")
    public T get(@PathVariable Long id) {
        return one(id);
    }
}
