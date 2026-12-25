// This shop takes payments without an x402 package. It needs three headers and two questions to the bank.

import io.javalin.Javalin;
import io.javalin.http.Context;
import io.javalin.json.JavalinJackson3;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.util.Base64;
import java.util.Collections;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Objects;
import java.util.UUID;
import java.util.concurrent.Callable;
import java.util.concurrent.CompletableFuture;
import java.util.concurrent.FutureTask;
import java.util.concurrent.TimeUnit;
import tools.jackson.core.JacksonException;
import tools.jackson.databind.JsonNode;
import tools.jackson.databind.json.JsonMapper;
import tools.jackson.databind.node.ObjectNode;

public class Shop {
    private static final JsonMapper JSON = JsonMapper.shared();
    private static final HttpClient HTTP = HttpClient.newHttpClient();
    private static final Map<String, Callable<String>> MENU = new LinkedHashMap<>();

    static {
        MENU.put("joke", () -> "Why don't jokes take credit cards? The fee is bigger than the punchline.");
        MENU.put("poem", () -> {
            Thread.sleep(1500); // a good poem takes a moment
            return "Roses are red, a cent is small. No account, no card, no form at all.";
        });
        MENU.put("song", () -> {
            throw new IllegalStateException("the song machine is broken");
        });
    }

    private static final ObjectNode PRICE = JSON.createObjectNode()
            .put("scheme", "exact")
            .put("network", System.getenv("NETWORK"))
            .put("amount", "10000") // one cent: USDC has six decimals
            .put("asset", "0x036CbD53842c5426634e7929541eC2318f3dCF7e") // USDC on Base Sepolia
            // The customer signs these, too (on Base, USDC is called "USD Coin").
            .set("extra", JSON.createObjectNode().put("name", "USDC").put("version", "2"))
            .put("payTo", System.getenv("PAY_TO"))
            .put("maxTimeoutSeconds", 300);

    // Lets customers number their orders.
    private static final JsonNode ORDER_NUMBER = JSON.readTree("""
        {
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
        """);

    // An answer is kept as data, so that the shop can give the same one again.
    private record Answer(int status, Map<String, String> headers, Map<String, String> body) {}

    private static Answer sell(Context ctx, JsonNode payment) throws Exception {
        JsonNode check = ask("verify", payment);
        if (!check.path("isValid").booleanValue(false)) {
            return askForMoney(ctx, check.path("invalidReason").stringValue(""), Map.of());
        }

        String item = ctx.queryParam("item");
        if (!MENU.containsKey(item)) {
            return new Answer(400, Map.of(), Map.of("error", "not on the menu"));
        }
        var goods = Map.of("item", item, "text", MENU.get(item).call()); // if this fails, the customer keeps the money

        JsonNode receipt = collect(payment);
        var headers = Map.of("PAYMENT-RESPONSE", pack(receipt), "Cache-Control", "private");
        if (!receipt.path("success").booleanValue(false)) {
            return askForMoney(ctx, receipt.path("errorReason").stringValue(""), headers);
        }
        return new Answer(200, headers, goods);
    }

    private static Answer askForMoney(Context ctx, String error, Map<String, String> headers) {
        // Every price notice has a new ticket on it. The customer's program sends it back together with the payment.
        var ticket = Map.of("info", Map.of("ticket", UUID.randomUUID()), "schema", Map.of("type", "object"));
        var extensions = Map.of("pickup-ticket", ticket, "payment-identifier", ORDER_NUMBER);
        ObjectNode notice = JSON.createObjectNode()
                .put("x402Version", 2)
                .put("error", error)
                .set("resource", JSON.createObjectNode().put("url", ctx.fullUrl()))
                .set("accepts", JSON.createArrayNode().add(PRICE))
                .set("extensions", JSON.valueToTree(extensions));
        var all = new HashMap<>(headers);
        all.put("PAYMENT-REQUIRED", pack(notice));
        return new Answer(402, all, Map.of("error", error));
    }

    private static String pack(JsonNode data) {
        return Base64.getEncoder().encodeToString(JSON.writeValueAsBytes(data));
    }

    private static JsonNode unpack(String text) {
        return JSON.readTree(Base64.getDecoder().decode(text));
    }

    // The bank checks and collects the payments. x402 calls it a facilitator.
    private static JsonNode ask(String question, JsonNode payment) {
        // This is our own price, not the copy that came with the payment: customers could have changed that.
        var signed = Map.of("x402Version", 2, "accepted", PRICE, "payload", payment);
        var body = Map.of("x402Version", 2, "paymentPayload", signed, "paymentRequirements", PRICE);
        var request = HttpRequest.newBuilder(URI.create(System.getenv("FACILITATOR_URL") + "/" + question))
                .header("Content-Type", "application/json")
                .POST(HttpRequest.BodyPublishers.ofString(JSON.writeValueAsString(body)))
                .build();
        var call = HTTP.sendAsync(request, HttpResponse.BodyHandlers.ofString());
        // Before Java 26, the timeout of an HttpRequest ends with the headers. This one covers the whole answer.
        var response = call.copy() // only the copy times out, so the call can still be cancelled
                .orTimeout(90, TimeUnit.SECONDS) // some payments take a while
                .whenComplete((done, error) -> call.cancel(true)) // hang up, or a silent bank keeps the line busy
                .join();
        JsonNode answer = JSON.readTree(response.body());
        if (!answer.path("isValid").isBoolean() && !answer.path("success").isBoolean()) {
            throw new IllegalStateException("the bank answers " + response.statusCode());
        }
        return answer;
    }

    // If the bank's answer gets lost, or the money is still on its way, ask again. The payment was good a moment
    // ago and nobody else is using it, so if it is used up now, that was us: it's paid. (Only the customer could
    // have cancelled it in that second. If you sell something expensive, look for the money on the blockchain.)
    private static JsonNode collect(JsonNode payment) {
        try {
            JsonNode receipt = ask("settle", payment);
            if (!receipt.path("errorReason").stringValue("").equals("settlement_pending")) {
                return receipt;
            }
        } catch (RuntimeException e) {
            // The answer got lost.
        }
        JsonNode receipt = ask("settle", payment);
        if (receipt.path("errorReason").stringValue("").equals("invalid_exact_evm_nonce_already_used")) {
            return receipt.asObject().put("success", true).without("errorReason");
        }
        return receipt;
    }

    // One order, one payment, one answer. If the connection breaks, the customer comes back with the same payment,
    // or starts all over with a new payment for the same order number. Either way, they get what they paid for,
    // and don't pay twice.
    // The payment becomes public on the blockchain. Only a ticket or an order number tells its customer from a
    // stranger, so without one, the shop forgets the order after the sale.
    // This memory is for one process. If you have more, keep it in a database they share.
    private static final Map<String, Order> orders = Collections.synchronizedMap(new HashMap<>());

    private record Order(String id, String url, FutureTask<Answer> answer) {}

    private static Answer remember(Context ctx) throws Exception {
        String header = Objects.requireNonNullElse(ctx.header("PAYMENT-SIGNATURE"), "");
        String url = ctx.fullUrl();
        ObjectNode payment;
        String key;
        String id;
        boolean secret;
        try {
            JsonNode signed = unpack(header);
            String from = signed.at("/payload/authorization/from").stringValue().toLowerCase();
            String nonce =
                    signed.at("/payload/authorization/nonce").stringValue().toLowerCase();
            key = from + " " + nonce; // this exists only once
            if (!key.matches("0x[0-9a-f]{40} 0x[0-9a-f]{64}")) {
                throw new IllegalArgumentException("unusual payment");
            }
            // An order is known by its number. If it has none, by the complete payment.
            String number = signed.at("/extensions/payment-identifier/info/id").stringValue("");
            boolean numbered = number.matches("[\\w-]{16,128}");
            id = numbered ? from + number : header;
            secret = numbered
                    || signed.at("/extensions/pickup-ticket/info/ticket").isString();
            // If the bank read a payment in another way than we do, one payment could look like two. So it only gets
            // these parts of it, and they have to be written as usual.
            payment = signed.path("payload").asObject().retain("signature", "authorization");
            payment.path("authorization")
                    .asObject()
                    .retain("from", "to", "value", "validAfter", "validBefore", "nonce");
        } catch (IllegalArgumentException | JacksonException e) {
            return askForMoney(ctx, "this costs one cent", Map.of()); // no payment yet, or one that nobody can read
        }

        List<String> keys = List.of(key, id);
        Order order = new Order(id, url, new FutureTask<>(() -> sellThenForget(ctx, payment, keys, secret)));
        Order first;
        synchronized (orders) { // looking and taking is one step, so nobody gets in between
            first = orders.getOrDefault(key, orders.getOrDefault(id, order));
            if (first == order) {
                keys.forEach(name -> orders.put(name, order));
            }
        }
        if (first == order) {
            order.answer().run(); // goes on if the connection breaks
        } else if (!first.id().equals(id) || !first.url().equals(url)) {
            return new Answer(409, Map.of(), Map.of("error", "this payment or order number is already in use"));
        }
        return first.answer().get(); // the same order again waits here, and gets the same answer
    }

    private static Answer sellThenForget(Context ctx, JsonNode payment, List<String> keys, boolean secret)
            throws Exception {
        Runnable forget = () -> orders.keySet().removeAll(keys);
        boolean sold = false;
        try {
            Answer answer = sell(ctx, payment);
            sold = answer.status() == 200;
            return answer;
        } finally {
            if (sold && secret) {
                CompletableFuture.delayedExecutor(10, TimeUnit.MINUTES).execute(forget);
            } else {
                forget.run(); // before the answer goes out, so the customer can come right back
            }
        }
    }

    // Lets web pages shop here.
    private static void openToWebPages(Context ctx) {
        ctx.header("Access-Control-Allow-Origin", "*");
        ctx.header("Access-Control-Allow-Headers", "*");
        ctx.header("Access-Control-Expose-Headers", "PAYMENT-REQUIRED, PAYMENT-RESPONSE");
    }

    public static void main(String[] args) {
        Javalin.start(config -> {
            config.jetty.host = "127.0.0.1";
            config.jetty.port = Integer.parseInt(System.getenv("PORT"));
            config.jsonMapper(new JavalinJackson3());
            config.concurrency.useVirtualThreads = true; // an order that waits doesn't hold up the others
            config.routes.get("/menu", ctx -> ctx.json(MENU.keySet()));
            config.routes.before(Shop::openToWebPages);
            config.routes.options("/buy", ctx -> ctx.status(204));
            config.routes.get("/buy", ctx -> {
                Answer answer = remember(ctx);
                answer.headers().forEach(ctx::header);
                ctx.status(answer.status()).json(answer.body());
            });
            config.routes.error(500, ctx -> ctx.json(Map.of("error", "something broke")));
        });
    }
}
