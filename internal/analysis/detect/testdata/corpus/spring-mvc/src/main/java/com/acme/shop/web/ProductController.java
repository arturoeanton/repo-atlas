package com.acme.shop.web;

import com.acme.shop.domain.Product;
import com.acme.shop.service.ProductService;
import java.util.List;
import org.springframework.web.bind.annotation.*;

@RestController
@RequestMapping("/api/products")
public class ProductController extends BaseCrudController<Product> {
    private final ProductService productService;

    public ProductController(ProductService productService) {
        this.productService = productService;
    }

    @Override
    protected List<Product> all() {
        return productService.findAll();
    }

    @Override
    protected Product one(Long id) {
        return productService.findById(id);
    }
}
