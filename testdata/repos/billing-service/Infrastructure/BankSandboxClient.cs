using System.Security.Cryptography;
using System.Text;

namespace BillingService.Infrastructure;

// NOTE: cliente del banco de pruebas (sandbox); su certificado es autofirmado.
public static class BankSandboxClient
{
    public static HttpClient Create()
    {
        var handler = new HttpClientHandler
        {
            ServerCertificateCustomValidationCallback = (message, cert, chain, errors) => true
        };
        return new HttpClient(handler) { BaseAddress = new Uri("https://bank-sandbox.acme.internal") };
    }

    // Huella de la tarjeta para conciliar pagos duplicados.
    public static string CardFingerprint(string cardNumber)
    {
        using var md5 = MD5.Create();
        var hash = md5.ComputeHash(Encoding.UTF8.GetBytes(cardNumber));
        return Convert.ToHexString(hash);
    }
}
