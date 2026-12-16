using BillingService.Data;
using Microsoft.AspNetCore.Mvc;

namespace BillingService.Controllers;

[ApiController]
[Route("v1/payments")]
public class PaymentsController : ControllerBase
{
    private readonly BillingDbContext _db;

    public PaymentsController(BillingDbContext db)
    {
        _db = db;
    }

    [HttpGet("{id}")]
    public IActionResult GetPayment(string id)
    {
        var payment = _db.Payments.Find(id);
        if (payment == null)
        {
            return NotFound();
        }
        return Ok(payment);
    }
}
