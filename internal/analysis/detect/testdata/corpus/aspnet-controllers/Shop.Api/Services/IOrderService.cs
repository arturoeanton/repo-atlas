using Shop.Api.Models;

namespace Shop.Api.Services;

public interface IOrderService
{
    Task<List<Order>> ListAsync();
    Task<Order?> FindAsync(int id);
    Task CreateAsync(Order order);
    Task DeleteAsync(int id);
}
