import { decodePaymentSignatureHeader } from "@x402/core/http";
import { HTTPFacilitatorClient } from "@x402/core/server";
import { SettleError } from "@x402/core/types";
import { ExactEvmScheme } from "@x402/evm/exact/server";
import {
  declarePaymentIdentifierExtension,
  extractPaymentIdentifier,
  PAYMENT_IDENTIFIER,
} from "@x402/extensions/payment-identifier";
import { withX402, x402ResourceServer } from "@x402/next";
import { NextResponse } from "next/server";
import { randomUUID } from "node:crypto";
import { menu } from "../../menu";

const { FACILITATOR_URL, PAY_TO, NETWORK } = process.env;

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

async function sell(request) {
  const item = request.nextUrl.searchParams.get("item");
  if (!Object.hasOwn(menu, item)) return NextResponse.json({ error: "not on the menu" }, { status: 400 });
  return NextResponse.json({ item, text: await menu[item]() });
}

// One order, one payment, one answer. If the connection breaks, the customer comes back with the same payment,
// or starts all over with a new payment for the same order number. Either way, they get what they paid for,
// and don't pay twice.
// The payment becomes public on the blockchain. Only a ticket or an order number tells its customer from a
// stranger, so without one, the shop forgets the order after the sale.
// This memory is for one process. If you have more, keep it in a database they share.
const orders = new Map();
const remember = (shop) => async (request) => {
  const payment = request.headers.get("PAYMENT-SIGNATURE");
  let key, id, secret;
  try {
    ({ key, id, secret } = read(payment));
  } catch {
    // No payment yet, or an unusual one. Hide it from the x402 package, which might accept it.
    request.headers.delete("PAYMENT-SIGNATURE");
    return shop(request);
  }

  const first = orders.get(key) ?? orders.get(id);
  if (first?.id === id && first.url === request.url) return (await first.answer).clone();
  if (first) return Response.json({ error: "this payment or order number is already in use" }, { status: 409 });

  const answer = Promise.resolve(shop(request));
  const order = { id, url: request.url, answer };
  orders.set(key, order).set(id, order);
  const forget = () => orders.delete(key) && orders.delete(id);
  const sold = await answer.then(
    ({ ok, headers }) => ok && headers.has("PAYMENT-RESPONSE"),
    () => false,
  );
  if (sold && secret) setTimeout(forget, 10 * 60 * 1000).unref();
  else forget();
  return (await answer).clone();
};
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

export const HEAD = () => new Response(null, { status: 405 }); // otherwise HEAD pays, too, but gets no goods

// next.config.mjs lets web pages shop here.
export const GET = remember(
  withX402(
    sell,
    {
      accepts: { scheme: "exact", price: "$0.01", network: NETWORK, payTo: PAY_TO },
      extensions: {
        "pickup-ticket": {},
        [PAYMENT_IDENTIFIER]: declarePaymentIdentifierExtension(), // lets customers number their orders
      },
    },
    till,
  ),
);
