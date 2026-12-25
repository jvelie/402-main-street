// This shop takes payments without an x402 package. It needs three headers and two questions to the bank.
#:sdk Microsoft.NET.Sdk.Web
// File-based apps are made ready for native AOT, which can't turn anonymous types into JSON.
#:property PublishAot=false

using System.Text.Json;
using System.Text.Json.Nodes;
using System.Text.RegularExpressions;
using Microsoft.AspNetCore.Http.Extensions;

var builder = WebApplication.CreateBuilder(args);

var menu = new OrderedDictionary<string, Func<Task<string>>>
{
    ["joke"] = () => Task.FromResult("Why don't jokes take credit cards? The fee is bigger than the punchline."),
    ["poem"] = async () =>
    {
        await Task.Delay(1500); // a good poem takes a moment
        return "Roses are red, a cent is small. No account, no card, no form at all.";
    },
    ["song"] = () => throw new InvalidOperationException("the song machine is broken"),
};

var price = new
{
    scheme = "exact",
    network = builder.Configuration["NETWORK"],
    amount = "10000", // one cent: USDC has six decimals
    asset = "0x036CbD53842c5426634e7929541eC2318f3dCF7e", // USDC on Base Sepolia
    extra = new { name = "USDC", version = "2" }, // the customer signs these, too (on Base, USDC is called "USD Coin")
    payTo = builder.Configuration["PAY_TO"],
    maxTimeoutSeconds = 300,
};
// The payment identifier lets customers number their orders.
var extensions = JsonNode.Parse("""
    {
      "payment-identifier": {
        "info": { "required": false },
        "schema": {
          "$schema": "https://json-schema.org/draft/2020-12/schema",
          "type": "object",
          "properties": {
            "required": { "type": "boolean" },
            "id": { "type": "string", "minLength": 16, "maxLength": 128, "pattern": "^[a-zA-Z0-9_-]+$" }
          },
          "required": ["required"]
        }
      }
    }
    """);

async Task<Answer> Sell(string url, string item, Payment? payment = null)
{
    Answer AskForMoney(string? error, params (string, string)[] headers)
    {
        var notice = new { x402Version = 2, error, resource = new { url }, accepts = new[] { price }, extensions };
        return new Answer(402, new { error }, [.. headers, ("PAYMENT-REQUIRED", Pack(notice))]);
    }

    if (payment is null) return AskForMoney("this costs one cent");
    var verdict = await Ask("verify", payment);
    if ((bool?)verdict["isValid"] is not true) return AskForMoney((string?)verdict["invalidReason"]);

    if (!menu.TryGetValue(item, out var make)) return new Answer(400, new { error = "not on the menu" });
    var text = await make(); // if this fails, the customer keeps the money

    var receipt = await Collect(payment);
    (string, string)[] headers = [("PAYMENT-RESPONSE", Pack(receipt)), ("Cache-Control", "private")];
    if ((bool?)receipt["success"] is not true) return AskForMoney((string?)receipt["errorReason"], headers);
    return new Answer(200, new { item, text }, headers);
}

static string Pack(object data) => Convert.ToBase64String(JsonSerializer.SerializeToUtf8Bytes(data));

// The bank checks and collects the payments. x402 calls it a facilitator.
var bank = new HttpClient { Timeout = TimeSpan.FromSeconds(90) }; // some payments take a while
async Task<JsonObject> Ask(string question, Payment payment)
{
    // This is our own price, not the copy that came with the payment: customers could have changed that.
    var signed = new { x402Version = 2, accepted = price, payload = payment };
    var body = new { x402Version = 2, paymentPayload = signed, paymentRequirements = price };
    using var response = await bank.PostAsJsonAsync($"{builder.Configuration["FACILITATOR_URL"]}/{question}", body);
    var answer = await response.Content.ReadFromJsonAsync<JsonObject>();
    if (answer?["isValid"] is null && answer?["success"] is null)
        throw new HttpRequestException($"the bank answers {(int)response.StatusCode}");
    return answer;
}

// If the bank's answer gets lost, or the money is still on its way, ask again. The payment was good a moment
// ago and nobody else is using it, so if it is used up now, that was us: it's paid. (Only the customer could
// have cancelled it in that second. If you sell something expensive, look for the money on the blockchain.)
async Task<JsonObject> Collect(Payment payment)
{
    try
    {
        var receipt = await Ask("settle", payment);
        if ((string?)receipt["errorReason"] != "settlement_pending") return receipt;
    }
    catch (Exception) { } // the answer got lost

    var second = await Ask("settle", payment);
    if ((string?)second["errorReason"] == "invalid_exact_evm_nonce_already_used")
    {
        second["success"] = true;
        second.Remove("errorReason");
    }
    return second;
}

// One order, one payment, one answer. If the connection breaks, the customer comes back with the same
// payment and gets what they paid for. If they start over with a new payment for the same order number,
// they don't pay twice. After the sale, only numbered orders are remembered: everything else in a payment
// becomes public on the blockchain.
// This memory is for one process. If you have more, keep it in a database they share.
var orders = new Dictionary<string, Order>();
async Task<Answer> Remember(HttpRequest request, string item = "")
{
    var header = request.Headers["PAYMENT-SIGNATURE"].ToString();
    var url = request.GetEncodedUrl();
    Payment payment;
    List<string> keys;
    try
    {
        var signed = JsonNode.Parse(Convert.FromBase64String(header))!;
        // If the bank read a payment in another way than we do, one payment could look like two. So it only gets
        // the parts that a Payment has here, and they have to be written as usual.
        payment = signed["payload"].Deserialize<Payment>(JsonSerializerOptions.Web)!;
        keys = [(payment.Authorization.From + payment.Authorization.Nonce).ToLowerInvariant()]; // this exists only once
        if (!Regex.IsMatch(keys[0], @"^0x[0-9a-f]{40}0x[0-9a-f]{64}\z")) throw new FormatException("unusual payment");
        var info = ((signed["extensions"] as JsonObject)?["payment-identifier"] as JsonObject)?["info"] as JsonObject;
        if (info?["id"] is JsonValue id && id.TryGetValue(out string? number) && Regex.IsMatch(number, @"^[A-Za-z0-9_-]{16,128}\z"))
            keys.Add(number); // anything else counts as no number
    }
    catch (Exception)
    {
        return await Sell(url, item); // no payment yet, or one that nobody can read
    }

    var order = new Order(header, url, new Lazy<Task<Answer>>(SellOnce)); // doesn't start before the keys are taken
    lock (orders)
    {
        var first = keys.Where(orders.ContainsKey).Select(key => orders[key]).FirstOrDefault();
        if (first is null) keys.ForEach(key => orders[key] = order);
        else if (first.Header == header && first.Url == url) order = first;
        else return new Answer(409, new { error = "this payment or order number is already in use" });
    }
    return await order.Answer.Value;

    // RequestAborted is left out on purpose: the order goes on when the customer's connection breaks.
    async Task<Answer> SellOnce()
    {
        var sold = false;
        try
        {
            var answer = await Sell(url, item, payment);
            sold = answer.Status == 200;
            return answer;
        }
        finally
        {
            if (sold && keys.Count > 1) _ = Task.Delay(TimeSpan.FromMinutes(10)).ContinueWith(_ => Forget());
            else Forget(); // before the answer goes out, so the customer can come right back
        }
    }
    void Forget()
    {
        lock (orders) keys.ForEach(key => orders.Remove(key));
    }
}

builder.Services.AddCors();
var app = builder.Build();
app.UseExceptionHandler(errorApp => errorApp.Run(context => context.Response.WriteAsJsonAsync(new { error = "something broke" })));
// Lets web pages shop here.
app.UseCors(policy => policy.AllowAnyOrigin().AllowAnyHeader().WithExposedHeaders("PAYMENT-REQUIRED", "PAYMENT-RESPONSE"));
app.MapGet("/menu", () => menu.Keys);
app.MapGet("/buy", Remember);
app.Run($"http://127.0.0.1:{builder.Configuration.GetValue<int>("PORT")}");

record Payment(string Signature, Authorization Authorization);
record Authorization(string From, string To, string Value, string ValidAfter, string ValidBefore, string Nonce);

// Everybody who sends the same order waits for the same answer.
record Order(string Header, string Url, Lazy<Task<Answer>> Answer);

// Like Results.Json, but with headers.
record Answer(int Status, object Body, params (string Name, string Value)[] Headers) : IResult
{
    public Task ExecuteAsync(HttpContext context)
    {
        context.Response.StatusCode = Status;
        foreach (var (name, value) in Headers) context.Response.Headers[name] = value;
        return context.Response.WriteAsJsonAsync(Body);
    }
}
