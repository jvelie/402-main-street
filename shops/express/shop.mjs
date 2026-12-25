import { decodePaymentSignatureHeader, encodePaymentResponseHeader } from "@x402/core/http";
import { HTTPFacilitatorClient } from "@x402/core/server";
import { SettleError } from "@x402/core/types";
import { ExactEvmScheme } from "@x402/evm/exact/server";
import { paymentMiddleware, x402ResourceServer } from "@x402/express";
import { declarePaymentIdentifierExtension, extractPaymentIdentifier, PAYMENT_IDENTIFIER } from "@x402/extensions/payment-identifier";
import cors from "cors";
import express from "express";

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
const pay = paymentMiddleware({
  "GET /buy": {
    accepts: { scheme: "exact", price: "$0.01", network: NETWORK, payTo: PAY_TO },
    extensions: { [PAYMENT_IDENTIFIER]: declarePaymentIdentifierExtension() }, // lets customers number their orders
  },
}, till);

const app = express();
app.use(cors({ exposedHeaders: ["PAYMENT-REQUIRED", "PAYMENT-RESPONSE"] })); // lets web pages shop here
app.get("/menu", (req, res) => res.json(Object.keys(menu)));
app.head("/buy", (req, res) => res.sendStatus(405)); // otherwise HEAD pays, too, but gets no goods

// One order, one payment, one answer. If the connection breaks, the customer comes back with the same
// payment and gets what they paid for. If they start over with a new payment for the same order number,
// they don't pay twice. After the sale, only numbered orders are remembered: everything else in a payment
// becomes public on the blockchain.
// This memory is for one process. If you have more, keep it in a database they share.
const orders = new Map();
app.use(async (req, res, next) => {
  const payment = req.get("PAYMENT-SIGNATURE");
  let keys;
  try {
    keys = keysOf(payment);
  } catch {
    delete req.headers["payment-signature"]; // no payment yet, or one that nobody can read
    return pay(req, res, next);
  }

  const first = keys.map((key) => orders.get(key)).find(Boolean);
  if (first) {
    const same = first.payment === payment && first.url === req.originalUrl;
    if (same) await first.done; // the shop may still be working on it
    if (same && first.goods) return res.set(first.headers).send(first.goods);
    return res.status(409).json({ error: "this payment or order number is already in use" });
  }

  const order = { payment, url: req.originalUrl, done: pay(req, res, next) };
  keys.forEach((key) => orders.set(key, order));
  await order.done.finally(() => order.goods || keys.forEach((key) => orders.delete(key)));
});
till.onAfterSettle(async ({ result, transportContext: { request, responseBody, responseHeaders } }) => {
  const keys = keysOf(request.paymentHeader);
  if (keys.length < 2) return; // the order has no number
  Object.assign(orders.get(keys[0]), {
    goods: responseBody,
    headers: { ...responseHeaders, "Cache-Control": "private", "PAYMENT-RESPONSE": encodePaymentResponseHeader(result) },
  });
  setTimeout(() => keys.forEach((key) => orders.delete(key)), 10 * 60 * 1000).unref();
});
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

app.get("/buy", async (req, res) => {
  const { item } = req.query;
  if (!Object.hasOwn(menu, item)) return res.status(400).json({ error: "not on the menu" });
  res.json({ item, text: await menu[item]() });
});

app.listen(PORT, "127.0.0.1");
