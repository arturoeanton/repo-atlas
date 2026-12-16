using Acme.Contracts.Payments;
using BillingService.Handlers;
using Grpc.Core;

namespace BillingService.Grpc;

public class PaymentGrpcService : PaymentService.PaymentServiceBase
{
    private readonly ChargeHandler _handler;

    public PaymentGrpcService(ChargeHandler handler)
    {
        _handler = handler;
    }

    public override async Task<Payment> RegisterPayment(RegisterPaymentRequest request, ServerCallContext context)
    {
        var payment = await _handler.Charge(request.InvoiceId, request.AmountCents);
        return new Payment { Id = payment.Id, InvoiceId = payment.InvoiceId, State = payment.State.ToString() };
    }
}
