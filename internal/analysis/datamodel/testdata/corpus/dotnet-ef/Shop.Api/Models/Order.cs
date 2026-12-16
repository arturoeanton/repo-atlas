using System.ComponentModel.DataAnnotations;

namespace Shop.Api.Models;

public class Order
{
    public int Id { get; set; }
    public int BuyerId { get; set; }
    public Customer Buyer { get; set; } = null!;
    public decimal Total { get; set; }
    public DateTime? ShippedAt { get; set; }
    [MaxLength(500)]
    public string? Notes { get; set; }
    public ICollection<OrderTag> Tags { get; set; } = new List<OrderTag>();
}

public class Tag
{
    public int Id { get; set; }
    public string Label { get; set; } = "";
}

public class OrderTag
{
    public int OrderId { get; set; }
    public Order Order { get; set; } = null!;
    public int TagId { get; set; }
    public Tag Tag { get; set; } = null!;
}
