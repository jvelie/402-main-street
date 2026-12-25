// This shop takes payments without an x402 package. It needs three headers and two questions to the bank.
const { PORT, FACILITATOR_URL, PAY_TO, NETWORK } = process.env;

const menu = {
  joke: () => "Why don't jokes take credit cards? The fee is bigger than the punchline.",
  poem: async () => {
    await Bun.sleep(1500); // a good poem takes a moment
    return "Roses are red, a cent is small. No account, no card, no form at all.";
  },
  song: () => {
    throw new Error("the song machine is broken");
  },
};

const price = {
  scheme: "exact",
  network: NETWORK,
  amount: "10000", // one cent: USDC has six decimals
  asset: "0x036CbD53842c5426634e7929541eC2318f3dCF7e", // USDC on Base Sepolia
  extra: { name: "USDC", version: "2" }, // the customer signs these, too (on Base, USDC is called "USD Coin")
  payTo: PAY_TO,
  maxTimeoutSeconds: 300,
};
const extensions = () => ({
  // Every price notice has a new ticket on it. The customer's program sends it back together with the payment.
  "pickup-ticket": { info: { ticket: crypto.randomUUID() }, schema: { type: "object" } },
  "payment-identifier": {
    // lets customers number their orders
    info: { required: false },
    schema: {
      $schema: "https://json-schema.org/draft/2020-12/schema",
      type: "object",
      properties: {
        required: { type: "boolean" },
        id: { type: "string", minLength: 16, maxLength: 128, pattern: "^[a-zA-Z0-9_-]+$" },
      },
      required: ["required"],
    },
  },
});

async function sell(request, payment) {
  const url = new URL(request.url);
  const askForMoney = (error, headers) =>
    Response.json(
      { error },
      {
        status: 402,
        headers: {
          ...headers,
          "PAYMENT-REQUIRED": pack({
            x402Version: 2,
            error,
            resource: { url: url.href },
            accepts: [price],
            extensions: extensions(),
          }),
        },
      },
    );
  if (!payment) return askForMoney("this costs one cent");
  const { isValid, invalidReason } = await ask("verify", payment);
  if (!isValid) return askForMoney(invalidReason);

  const item = url.searchParams.get("item");
  if (!Object.hasOwn(menu, item)) return Response.json({ error: "not on the menu" }, { status: 400 });
  const text = await menu[item](); // if this fails, the customer keeps the money

  const receipt = await collect(payment);
  const headers = { "PAYMENT-RESPONSE": pack(receipt), "Cache-Control": "private" };
  return receipt.success ? Response.json({ item, text }, { headers }) : askForMoney(receipt.errorReason, headers);
}

const pack = (data) => Buffer.from(JSON.stringify(data)).toString("base64");
const unpack = (text) => JSON.parse(Buffer.from(text, "base64"));

// The bank checks and collects the payments. x402 calls it a facilitator.
async function ask(question, payment) {
  const response = await fetch(`${FACILITATOR_URL}/${question}`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    // This is our own price, not the copy that came with the payment: customers could have changed that.
    body: JSON.stringify({
      x402Version: 2,
      paymentPayload: { x402Version: 2, accepted: price, payload: payment },
      paymentRequirements: price,
    }),
  });
  const answer = await response.json();
  if (!("isValid" in answer || "success" in answer)) throw new Error(`the bank answers ${response.status}`);
  return answer;
}

// If the bank's answer gets lost, or the money is still on its way, ask again. The payment was good a moment
// ago and nobody else is using it, so if it is used up now, that was us: it's paid. (Only the customer could
// have cancelled it in that second. If you sell something expensive, look for the money on the blockchain.)
async function collect(payment) {
  let receipt = await ask("settle", payment).catch(() => null);
  if (!receipt || receipt.errorReason === "settlement_pending") {
    receipt = await ask("settle", payment);
    if (receipt.errorReason === "invalid_exact_evm_nonce_already_used")
      receipt = { ...receipt, success: true, errorReason: undefined };
  }
  return receipt;
}

// One order, one payment, one answer. If the connection breaks, the customer comes back with the same payment,
// or starts all over with a new payment for the same order number. Either way, they get what they paid for,
// and don't pay twice.
// The payment becomes public on the blockchain. Only a ticket or an order number tells its customer from a
// stranger, so without one, the shop forgets the order after the sale.
// This memory is for one process. If you have more, keep it in a database they share.
const orders = new Map();
async function remember(request) {
  const header = request.headers.get("PAYMENT-SIGNATURE");
  let payment, key, id, secret;
  try {
    const {
      payload: { signature, authorization },
      extensions,
    } = unpack(header);
    const { from, to, value, validAfter, validBefore, nonce } = authorization;
    key = `${from} ${nonce}`.toLowerCase(); // this exists only once
    // If the bank read a payment in another way than we do, one payment could look like two. So it only gets
    // these parts of it, and they have to be written as usual.
    payment = { signature, authorization: { from, to, value, validAfter, validBefore, nonce } };
    if (!/^0x[0-9a-f]{40} 0x[0-9a-f]{64}$/.test(key)) throw new Error("unusual payment");
    // An order is known by its number. If it has none, by the complete payment.
    const number = extensions?.["payment-identifier"]?.info?.id;
    const numbered = /^[\w-]{16,128}$/.test(number);
    id = numbered ? from.toLowerCase() + number : header;
    secret = numbered || extensions?.["pickup-ticket"]?.info?.ticket;
  } catch {
    return sell(request); // no payment yet, or one that nobody can read
  }

  const first = orders.get(key) ?? orders.get(id);
  if (first?.id === id && first.url === request.url) return (await first.answer).clone();
  if (first) return Response.json({ error: "this payment or order number is already in use" }, { status: 409 });

  const answer = sell(request, payment);
  const order = { id, url: request.url, answer };
  orders.set(key, order).set(id, order);
  const forget = () => orders.delete(key) && orders.delete(id);
  const sold = await answer.then(
    ({ ok }) => ok,
    () => false,
  );
  if (sold && secret) setTimeout(forget, 10 * 60 * 1000);
  else forget();
  return (await answer).clone();
}

// Lets web pages shop here, and see it when something breaks.
const openToWebPages = (shop) => async (request) => {
  const response = await shop(request).catch((error) => {
    console.error(error);
    return Response.json({ error: "something broke" }, { status: 500 });
  });
  response.headers.set("Access-Control-Allow-Origin", "*");
  response.headers.set("Access-Control-Allow-Headers", "*");
  response.headers.set("Access-Control-Expose-Headers", "PAYMENT-REQUIRED, PAYMENT-RESPONSE");
  return response;
};

Bun.serve({
  hostname: "127.0.0.1",
  port: PORT,
  idleTimeout: 60, // some payments take a while
  routes: {
    "/menu": openToWebPages(async () => Response.json(Object.keys(menu))),
    "/buy": {
      GET: openToWebPages(remember),
      HEAD: () => new Response(null, { status: 405 }), // otherwise HEAD pays, too, but gets no goods
      OPTIONS: openToWebPages(async () => new Response(null, { status: 204 })),
    },
  },
});
