using System.Data;
using Dapper;
using Microsoft.Data.SqlClient;
using Microsoft.EntityFrameworkCore;
using Shop.Api.Data;
using Shop.Api.Models;

namespace Shop.Api.Repositories;

public class OrderQueries
{
    private readonly ShopContext _db;
    private readonly IDbConnection _conn;

    public OrderQueries(ShopContext db, IDbConnection conn) { _db = db; _conn = conn; }

    public Task<List<Order>> Recent(int buyerId) =>
        _db.Orders.Where(o => o.BuyerId == buyerId).ToListAsync();

    public async Task<IEnumerable<Order>> ByBuyer(int buyerId) =>
        await _conn.QueryAsync<Order>("SELECT * FROM sales_orders WHERE BuyerId = @buyerId", new { buyerId });

    public Task<int> ResetTotals() =>
        _conn.ExecuteAsync("UPDATE sales_orders SET Total = 0");

    public async Task AddTag(Tag t)
    {
        _db.Tags.Add(t);
        await _db.SaveChangesAsync();
    }
}
