using Microsoft.AspNetCore.Mvc;

namespace AspApp.Controllers;

[ApiController]
[Route("tickets")]
public class TicketsController : ControllerBase
{
    [HttpPost] // want: unauthenticated-endpoint
    public IActionResult Open(string subject)
    {
        return Ok();
    }
}
