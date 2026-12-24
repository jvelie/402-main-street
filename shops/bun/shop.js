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
  extra: { name: "USDC", version: "2" }, // the customer signs these with the payment
  payTo: PAY_TO,
  maxTimeoutSeconds: 300,
};
const extensions = {
  "payment-identifier": { // lets customers number their orders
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
};

async function sell(request, payment) {
  const url = new URL(request.url);
  const askForMoney = (error, headers) => Response.json({ error }, {
    status: 402,
    headers: { ...headers, "PAYMENT-REQUIRED": pack({ x402Version: 2, error, resource: { url: url.href }, accepts: [price], extensions }) },
  });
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
    body: JSON.stringify({ x402Version: 2, paymentPayload: payment, paymentRequirements: price }),
  });
  const answer = await response.json();
  if (!("isValid" in answer || "success" in answer)) throw new Error(`the bank answers ${response.status}`);
  return answer;
}

// If the bank's answer gets lost, ask again: the payment was good a moment ago and nobody else is using it,
// so if it is used up now, the lost answer was a yes.
async function collect(payment) {
  let receipt = await ask("settle", payment).catch(() => null);
  if (!receipt) {
    receipt = await ask("settle", payment);
    if (receipt.errorReason === "invalid_exact_evm_nonce_already_used") receipt = { ...receipt, success: true, errorReason: undefined };
  }
  if (receipt.errorReason === "settlement_pending") receipt = await ask("settle", payment); // it may have arrived by now
  return receipt;
}

// One order, one payment, one answer. If the connection breaks, the customer comes back with the same
// payment and gets what they paid for. If they start over with a new payment for the same order number,
// they don't pay twice. After the sale, only numbered orders are remembered: everything else in a payment
// becomes public on the blockchain.
// This memory is for one server. If you have more, keep it in a database they share.
const orders = new Map();
async function remember(request) {
  const header = request.headers.get("PAYMENT-SIGNATURE");
  let payment, keys;
  try {
    payment = unpack(header);
    const { from, nonce } = payment.payload.authorization; // together, they exist only once
    const { id } = payment.extensions?.["payment-identifier"]?.info ?? {};
    keys = [(from + nonce).toLowerCase().replaceAll("0x", "")];
    if (/^[\w-]{16,128}$/.test(id)) keys.push(id);
  } catch {
    return sell(request); // no payment yet, or one that nobody can read
  }

  const first = keys.map((key) => orders.get(key)).find(Boolean);
  if (first?.header === header && first.url === request.url) return (await first.answer).clone();
  if (first) return Response.json({ error: "this payment or order number is already in use" }, { status: 409 });

  const answer = sell(request, payment);
  keys.forEach((key) => orders.set(key, { header, url: request.url, answer }));
  const forget = () => keys.forEach((key) => orders.delete(key));
  const sold = await answer.then(({ ok }) => ok, () => false);
  if (sold && keys.length > 1) setTimeout(forget, 10 * 60 * 1000);
  else forget();
  return (await answer).clone();
}

// Lets web pages shop here.
const openToWebPages = (shop) => async (request) => {
  const response = await shop(request);
  response.headers.set("Access-Control-Allow-Origin", "*");
  response.headers.set("Access-Control-Allow-Headers", "PAYMENT-SIGNATURE");
  response.headers.set("Access-Control-Expose-Headers", "PAYMENT-REQUIRED, PAYMENT-RESPONSE");
  return response;
};

Bun.serve({
  hostname: "127.0.0.1",
  port: PORT,
  idleTimeout: 60, // some payments take a while
  routes: {
    "/menu": () => Response.json(Object.keys(menu)),
    "/buy": { GET: openToWebPages(remember), OPTIONS: openToWebPages(() => new Response(null, { status: 204 })) },
  },
  error: (error) => {
    console.error(error);
    return Response.json({ error: "something broke" }, { status: 500 });
  },
});
