using BillingService.Data;
using BillingService.Domain;

namespace BillingService.Handlers;

public class ChargeHandler
{
    private readonly BillingDbContext _db;

    public ChargeHandler(BillingDbContext db)
    {
        _db = db;
    }

    public async Task<Payment> Charge(string invoiceId, long amountCents)
    {
        var payment = new Payment { InvoiceId = invoiceId, AmountCents = amountCents };
        if (amountCents <= 0)
        {
            payment.State = PaymentState.Failed;
        }
        else if (payment.State == PaymentState.Pending)
        {
            payment.State = PaymentState.Authorized;
        }
        _db.Payments.Add(payment);
        await _db.SaveChangesAsync();
        return payment;
    }

    public async Task Capture(Payment payment)
    {
        if (payment.State == PaymentState.Authorized)
        {
            payment.State = PaymentState.Captured;
            await _db.SaveChangesAsync();
            _db.Database.ExecuteSqlRaw("UPDATE invoices SET status = 'PAID' WHERE id = {0}", payment.InvoiceId);
        }
    }
}
