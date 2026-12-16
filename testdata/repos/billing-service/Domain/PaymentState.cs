namespace BillingService.Domain;

public enum PaymentState
{
    Pending,
    Authorized,
    Captured,
    Failed
}

public class Payment
{
    public string Id { get; set; } = "";
    public string InvoiceId { get; set; } = "";
    public long AmountCents { get; set; }
    public PaymentState State { get; set; } = PaymentState.Pending;
    public string CardLast4 { get; set; } = "";
    public string PayerEmail { get; set; } = "";
}
