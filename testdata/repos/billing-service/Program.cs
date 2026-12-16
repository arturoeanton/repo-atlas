using BillingService.Consumers;
using BillingService.Data;
using BillingService.Grpc;
using BillingService.Handlers;

var builder = WebApplication.CreateBuilder(args);
builder.Services.AddGrpc();
builder.Services.AddControllers();
builder.Services.AddDbContext<BillingDbContext>();
builder.Services.AddScoped<ChargeHandler>();
builder.Services.AddHostedService<InvoiceIssuedConsumer>();

var app = builder.Build();
app.MapGrpcService<PaymentGrpcService>();
app.MapControllers();
app.MapGet("/healthz", () => Results.Ok("ok"));
app.Run();
