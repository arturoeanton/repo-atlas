using Microsoft.EntityFrameworkCore;
using Shop.Api.Models;

namespace Shop.Api.Data;

public class ShopContext : DbContext
{
    public ShopContext(DbContextOptions<ShopContext> options) : base(options) { }

    public DbSet<Customer> Customers => Set<Customer>();
    public DbSet<Order> Orders => Set<Order>();
    public DbSet<Tag> Tags => Set<Tag>();
    public DbSet<OrderTag> OrderTags => Set<OrderTag>();

    protected override void OnModelCreating(ModelBuilder modelBuilder)
    {
        modelBuilder.Entity<Order>().ToTable("sales_orders");
        modelBuilder.Entity<Order>()
            .HasOne(o => o.Buyer)
            .WithMany(c => c.Orders)
            .HasForeignKey(o => o.BuyerId);
        modelBuilder.Entity<Customer>().OwnsOne(c => c.Address);
        modelBuilder.Entity<Customer>().HasIndex(c => c.Email).IsUnique();
        modelBuilder.Entity<OrderTag>().HasKey(ot => new { ot.OrderId, ot.TagId });
    }
}
