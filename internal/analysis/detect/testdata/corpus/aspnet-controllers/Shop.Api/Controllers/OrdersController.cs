using Microsoft.AspNetCore.Mvc;
using Shop.Api.Models;
using Shop.Api.Services;

namespace Shop.Api.Controllers;

[ApiController]
[Route("api/[controller]")]
public class OrdersController : ControllerBase
{
    private readonly IOrderService _orders;
    private readonly HttpClient _http;

    public OrdersController(IOrderService orders, HttpClient http)
    {
        _orders = orders;
        _http = http;
    }

    [HttpGet]
    public async Task<IActionResult> GetAll() => Ok(await _orders.ListAsync());

    [HttpGet("{id:int}")]
    public async Task<IActionResult> GetById(int id)
    {
        var order = await _orders.FindAsync(id);
        return order is null ? NotFound() : Ok(order);
    }

    [HttpPost]
    public async Task<IActionResult> Create(Order order)
    {
        await _orders.CreateAsync(order);
        return Created($"/api/orders/{order.Id}", order);
    }

    [HttpDelete("{id}")]
    public async Task<IActionResult> Delete(int id)
    {
        await _orders.DeleteAsync(id);
        return NoContent();
    }

    [HttpGet("~/health")]
    public async Task<IActionResult> Health()
    {
        var res = await _http.GetAsync("https://status.example.com/api/ping");
        return Ok(res.StatusCode);
    }
}
