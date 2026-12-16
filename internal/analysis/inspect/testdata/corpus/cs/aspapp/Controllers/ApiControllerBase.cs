using Microsoft.AspNetCore.Authorization;
using Microsoft.AspNetCore.Mvc;

namespace AspApp.Controllers;

[ApiController]
[Authorize]
public abstract class ApiControllerBase : ControllerBase
{
}
