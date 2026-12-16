using BillingService.Handlers;
using Confluent.Kafka;

namespace BillingService.Consumers;

public class InvoiceIssuedConsumer : BackgroundService
{
    private readonly IServiceProvider _services;
    private readonly IConfiguration _config;

    public InvoiceIssuedConsumer(IServiceProvider services, IConfiguration config)
    {
        _services = services;
        _config = config;
    }

    protected override async Task ExecuteAsync(CancellationToken stoppingToken)
    {
        var conf = new ConsumerConfig { GroupId = _config["Kafka:GroupId"], BootstrapServers = _config["Kafka:BootstrapServers"] };
        using var consumer = new ConsumerBuilder<string, string>(conf).Build();
        consumer.Subscribe("factura.emitida");
        while (!stoppingToken.IsCancellationRequested)
        {
            var result = consumer.Consume(stoppingToken);
            using var scope = _services.CreateScope();
            var handler = scope.ServiceProvider.GetRequiredService<ChargeHandler>();
            await handler.Charge(result.Message.Key, 0);
        }
    }
}
