import { serve } from "@hono/node-server";
import { decodePaymentSignatureHeader } from "@x402/core/http";
import { HTTPFacilitatorClient } from "@x402/core/server";
import { SettleError } from "@x402/core/types";
import { ExactEvmScheme } from "@x402/evm/exact/server";
import { declarePaymentIdentifierExtension, extractPaymentIdentifier, PAYMENT_IDENTIFIER } from "@x402/extensions/payment-identifier";
import { paymentMiddleware, x402ResourceServer } from "@x402/hono";
import { Hono } from "hono";
import { cors } from "hono/cors";

const { PORT, FACILITATOR_URL, PAY_TO, NETWORK } = process.env;

const menu = {
  joke: () => "Why don't jokes take credit cards? The fee is bigger than the punchline.",
  poem: async () => {
    await new Promise((done) => setTimeout(done, 1500)); // a good poem takes a moment
    return "Roses are red, a cent is small. No account, no card, no form at all.";
  },
  song: () => {
    throw new Error("the song machine is broken");
  },
};

// The bank checks and collects the payments. If its answer gets lost, ask again: the payment was good a
// moment ago and nobody else is using it, so if it is used up now, the lost answer was a yes. (Only the
// customer could have cancelled it in that second. If you sell something expensive, look for the money
// on the blockchain.)
class Bank extends HTTPFacilitatorClient {
  async settle(...payment) {
    try {
      return await super.settle(...payment);
    } catch (error) {
      if (error instanceof SettleError) throw error; // the bank did answer, and it was a no
      const receipt = await super.settle(...payment);
      const paid = receipt.success || receipt.errorReason === "invalid_exact_evm_nonce_already_used";
      return paid ? { ...receipt, success: true, errorReason: undefined } : receipt;
    }
  }
}
const till = new x402ResourceServer(new Bank({ url: FACILITATOR_URL })).register(NETWORK, new ExactEvmScheme());

const app = new Hono();
app.use(cors({ origin: "*", exposeHeaders: ["PAYMENT-REQUIRED", "PAYMENT-RESPONSE"] })); // lets web pages shop here
app.get("/menu", (c) => c.json(Object.keys(menu)));
app.use("/buy", (c, next) => (c.req.method === "HEAD" ? c.body(null, 405) : next())); // otherwise HEAD pays, but gets no goods
app.use(paymentMiddleware({
  "GET /buy": {
    accepts: { scheme: "exact", price: "$0.01", network: NETWORK, payTo: PAY_TO },
    extensions: { [PAYMENT_IDENTIFIER]: declarePaymentIdentifierExtension() }, // lets customers number their orders
  },
}, till));
app.get("/buy", async (c) => {
  const item = c.req.query("item");
  if (!Object.hasOwn(menu, item)) return c.json({ error: "not on the menu" }, 400);
  return c.json({ item, text: await menu[item]() });
});

// One order, one payment, one answer. If the connection breaks, the customer comes back with the same
// payment and gets what they paid for. If they start over with a new payment for the same order number,
// they don't pay twice. After the sale, only numbered orders are remembered: everything else in a payment
// becomes public on the blockchain.
// This memory is for one process. If you have more, keep it in a database they share.
const orders = new Map();
const remember = (shop) => async (request) => {
  const payment = request.headers.get("PAYMENT-SIGNATURE");
  let keys;
  try {
    keys = keysOf(payment);
  } catch {
    request.headers.delete("PAYMENT-SIGNATURE"); // no payment yet, or one that nobody can read
    return shop(request);
  }

  const first = keys.map((key) => orders.get(key)).find(Boolean);
  if (first?.payment === payment && first.url === request.url) return (await first.answer).clone();
  if (first) return Response.json({ error: "this payment or order number is already in use" }, { status: 409 });

  const answer = Promise.resolve(shop(request));
  keys.forEach((key) => orders.set(key, { payment, url: request.url, answer }));
  const forget = () => keys.forEach((key) => orders.delete(key));
  const sold = await answer.then(({ ok, headers }) => ok && headers.has("PAYMENT-RESPONSE"), () => false);
  if (sold && keys.length > 1) setTimeout(forget, 10 * 60 * 1000).unref();
  else forget();
  return (await answer).clone();
};
function keysOf(payment) {
  const signed = decodePaymentSignatureHeader(payment);
  const { authorization, permit2Authorization } = signed.payload;
  const key = (authorization.from + authorization.nonce).toLowerCase(); // this exists only once
  // A bank could read an unusual payment in another way than we do, and then one payment would look like two.
  const names = [signed, signed.payload, authorization].flatMap(Object.keys).map((name) => name.toLowerCase());
  const twice = names.length > new Set(names).size; // such as "nonce" and "Nonce"
  if (twice || permit2Authorization || !/^0x[0-9a-f]{40}0x[0-9a-f]{64}$/.test(key)) throw new Error("unusual payment");
  return [key, extractPaymentIdentifier(signed)].filter(Boolean);
}

serve({ fetch: remember(app.fetch), hostname: "127.0.0.1", port: Number(PORT) });
