package com.acme.shop.repo;

import com.acme.shop.domain.Customer;
import org.springframework.data.jpa.repository.JpaRepository;
import org.springframework.data.jpa.repository.Modifying;
import org.springframework.data.jpa.repository.Query;
import java.util.List;
import java.util.Optional;

public interface CustomerRepository extends JpaRepository<Customer, Long> {

    @Query("SELECT c FROM Customer c WHERE c.email = :email")
    Optional<Customer> byEmail(String email);

    @Query(value = "SELECT * FROM sales.customers WHERE full_name ILIKE ?1", nativeQuery = true)
    List<Customer> searchNative(String q);

    @Modifying
    @Query("UPDATE PurchaseOrder o SET o.status = 'CANCELLED'")
    int cancelAll();

    @Query("select o from PurchaseOrder o join o.customer c where c.id = :id")
    List<Object> ordersOf(Long id);
}
