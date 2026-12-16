namespace Shop.Api.Models;

public class Customer
{
    public int Id { get; set; }
    public string Name { get; set; } = "";
    public string? Email { get; set; }
    public Address Address { get; set; } = new();
    public ICollection<Order> Orders { get; set; } = new List<Order>();
}

public class Address
{
    public string Street { get; set; } = "";
    public string City { get; set; } = "";
}
