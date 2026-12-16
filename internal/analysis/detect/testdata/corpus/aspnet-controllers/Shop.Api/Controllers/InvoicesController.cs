using Microsoft.AspNetCore.Mvc;

namespace Shop.Api.Controllers;

public class InvoicesController : ApiControllerBase
{
    [HttpGet]
    public IActionResult List() => Ok(Array.Empty<string>());
}
