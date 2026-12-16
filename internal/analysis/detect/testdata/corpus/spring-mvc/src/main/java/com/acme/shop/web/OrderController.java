package com.acme.shop.web;

import com.acme.shop.domain.Order;
import com.acme.shop.service.OrderService;
import java.util.List;
import org.springframework.web.bind.annotation.*;
import org.springframework.web.client.RestTemplate;

@RestController
@RequestMapping(Routes.ORDERS)
public class OrderController {
    private final OrderService orderService;
    private final RestTemplate restTemplate = new RestTemplate();

    public OrderController(OrderService orderService) {
        this.orderService = orderService;
    }

    @GetMapping
    public List<Order> list() {
        return orderService.findAll();
    }

    @PostMapping(value = {"/import", "/bulk"})
    public void importOrders(@RequestBody List<Order> orders) {
        orderService.saveAll(orders);
    }

    @GetMapping("/rates")
    public String rates() {
        return restTemplate.getForObject("https://rates.example.com/v1/latest", String.class);
    }
}
