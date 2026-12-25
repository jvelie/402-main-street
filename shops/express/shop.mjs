import { decodePaymentSignatureHeader, encodePaymentResponseHeader } from "@x402/core/http";
import { HTTPFacilitatorClient } from "@x402/core/server";
import { SettleError } from "@x402/core/types";
import { ExactEvmScheme } from "@x402/evm/exact/server";
import { paymentMiddleware, x402ResourceServer } from "@x402/express";
import {
  declarePaymentIdentifierExtension,
  extractPaymentIdentifier,
  PAYMENT_IDENTIFIER,
} from "@x402/extensions/payment-identifier";
import cors from "cors";
import express from "express";
import { randomUUID } from "node:crypto";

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

// The bank checks and collects the payments. If its answer gets lost, or the money is still on its way, ask
// again. The payment was good a moment ago and nobody else is using it, so if it is used up now, that was us:
// it's paid. (Only the customer could have cancelled it in that second. If you sell something expensive, look
// for the money on the blockchain.)
class Bank extends HTTPFacilitatorClient {
  async settle(payment, price) {
    try {
      const receipt = await super.settle(payment, price);
      if (receipt.errorReason !== "settlement_pending") return receipt;
    } catch (error) {
      // Some banks say no with status 400.
      if (error instanceof SettleError && error.errorReason !== "settlement_pending") throw error;
    }
    const receipt = await super.settle(payment, price).catch((error) => error);
    if (receipt.errorReason === "invalid_exact_evm_nonce_already_used") {
      return { success: true, transaction: "", network: price.network, payer: receipt.payer };
    }
    if (receipt instanceof Error) throw receipt;
    return receipt;
  }
}
const till = new x402ResourceServer(new Bank({ url: FACILITATOR_URL })).register(NETWORK, new ExactEvmScheme());
// Every price notice has a new ticket on it. The customer's program sends it back together with the payment.
till.registerExtension({
  key: "pickup-ticket",
  dynamicInfoFields: ["ticket"],
  enrichDeclaration: () => ({ info: { ticket: randomUUID() }, schema: { type: "object" } }),
});
const pay = paymentMiddleware(
  {
    "GET /buy": {
      accepts: { scheme: "exact", price: "$0.01", network: NETWORK, payTo: PAY_TO },
      extensions: {
        "pickup-ticket": {},
        [PAYMENT_IDENTIFIER]: declarePaymentIdentifierExtension(), // lets customers number their orders
      },
    },
  },
  till,
);

const app = express();
app.use(cors({ exposedHeaders: ["PAYMENT-REQUIRED", "PAYMENT-RESPONSE"] })); // lets web pages shop here
app.get("/menu", (req, res) => res.json(Object.keys(menu)));
app.head("/buy", (req, res) => res.sendStatus(405)); // otherwise HEAD pays, too, but gets no goods

// One order, one payment, one answer. If the connection breaks, the customer comes back with the same payment,
// or starts all over with a new payment for the same order number. Either way, they get what they paid for,
// and don't pay twice.
// The payment becomes public on the blockchain. Only a ticket or an order number tells its customer from a
// stranger, so without one, the shop forgets the order after the sale.
// This memory is for one process. If you have more, keep it in a database they share.
const orders = new Map();
app.use(async function remember(req, res, next) {
  const payment = req.get("PAYMENT-SIGNATURE");
  let key, id, secret;
  try {
    ({ key, id, secret } = read(payment));
  } catch {
    // No payment yet, or an unusual one. Hide it from the x402 package, which might accept it.
    delete req.headers["payment-signature"];
    return pay(req, res, next);
  }

  const first = orders.get(key) ?? orders.get(id);
  if (first) {
    if (first.id !== id || first.url !== req.originalUrl) {
      return res.status(409).json({ error: "this payment or order number is already in use" });
    }
    await first.done; // the shop may still be working on it
    if (first.goods) return res.set(first.headers).send(first.goods);
    // That didn't work out. The same payment may try again, because it only counts once. A new one would come on top.
    if (first.key === key) return remember(req, res, next);
    return res.status(503).json({ error: "the first payment for this order didn't work out" });
  }

  delete req.headers["if-none-match"]; // whoever pays gets the goods, and not just a 304
  const order = { key, id, url: req.originalUrl, done: pay(req, res, next) };
  orders.set(key, order).set(id, order);
  const forget = () => orders.delete(key) && orders.delete(id);
  await order.done.finally(() => {
    if (order.goods && secret) setTimeout(forget, 10 * 60 * 1000).unref();
    else forget();
  });
});
till.onAfterSettle(async ({ result, transportContext: { request, responseBody, responseHeaders } }) => {
  Object.assign(orders.get(read(request.paymentHeader).key), {
    goods: responseBody,
    headers: {
      ...responseHeaders,
      "Cache-Control": "private",
      "PAYMENT-RESPONSE": encodePaymentResponseHeader(result),
    },
  });
});
function read(payment) {
  const signed = decodePaymentSignatureHeader(payment);
  const { authorization, permit2Authorization } = signed.payload;
  const from = authorization.from.toLowerCase();
  const key = `${from} ${authorization.nonce.toLowerCase()}`; // this exists only once
  // A bank could read an unusual payment in another way than we do, and then one payment would look like two.
  const names = [signed, signed.payload, authorization].flatMap(Object.keys).map((name) => name.toLowerCase());
  const twice = names.length > new Set(names).size; // such as "nonce" and "Nonce"
  if (twice || permit2Authorization || !/^0x[0-9a-f]{40} 0x[0-9a-f]{64}$/.test(key)) throw new Error("unusual payment");
  // An order is known by its number. If it has none, by the complete payment.
  const number = extractPaymentIdentifier(signed);
  const id = number ? from + number : payment;
  return { key, id, secret: number ?? signed.extensions?.["pickup-ticket"]?.info?.ticket };
}

app.get("/buy", async (req, res) => {
  const { item } = req.query;
  if (!Object.hasOwn(menu, item)) return res.status(400).json({ error: "not on the menu" });
  res.json({ item, text: await menu[item]() });
});

app.listen(PORT, "127.0.0.1");
