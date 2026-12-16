using System.Diagnostics;
using System.Security.Cryptography;
using Microsoft.AspNetCore.Mvc;

namespace AspApp.Controllers;

[Route("orders")]
public class OrdersController : ApiControllerBase
{
    [HttpPost]
    public IActionResult Create(string sku)
    {
        return Ok();
    }

    [HttpGet("export")]
    public IActionResult Export(string name)
    {
        var bytes = System.IO.File.ReadAllBytes("/srv/exports/" + name); // want: path-traversal
        return File(bytes, "application/octet-stream");
    }

    [HttpPost("print")]
    public IActionResult Print(string file)
    {
        Process.Start("lp", "-d office " + file); // want: command-injection
        return Ok();
    }

    private static string CacheKey(string query)
    {
        using var md5 = MD5.Create();
        return Convert.ToHexString(md5.ComputeHash(System.Text.Encoding.UTF8.GetBytes(query)));
    }
}
