using Microsoft.EntityFrameworkCore;
using Shop.Api.Data;
using Shop.Api.Models;

namespace Shop.Api.Services;

public class OrderService : IOrderService
{
    private readonly AppDbContext _db;

    public OrderService(AppDbContext db) => _db = db;

    public Task<List<Order>> ListAsync() => _db.Orders.ToListAsync();

    public Task<Order?> FindAsync(int id) => _db.Orders.FirstOrDefaultAsync(o => o.Id == id);

    public async Task CreateAsync(Order order)
    {
        _db.Orders.Add(order);
        await _db.SaveChangesAsync();
    }

    public async Task DeleteAsync(int id)
    {
        var o = await _db.Orders.FindAsync(id);
        if (o != null) { _db.Orders.Remove(o); await _db.SaveChangesAsync(); }
    }
}
