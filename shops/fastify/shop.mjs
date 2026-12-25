import { HTTPFacilitatorClient } from "@x402/core/server";
import { ExactEvmScheme } from "@x402/evm/exact/server";
import { paymentMiddleware, x402ResourceServer } from "@x402/fastify";
import Fastify from "fastify";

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

const till = new x402ResourceServer(new HTTPFacilitatorClient({ url: FACILITATOR_URL })).register(
  NETWORK,
  new ExactEvmScheme(),
);

const app = Fastify({ exposeHeadRoutes: false }); // otherwise HEAD pays, too, but gets no goods
app.get("/menu", async () => Object.keys(menu));

paymentMiddleware(
  app,
  {
    "GET /buy": { accepts: { scheme: "exact", price: "$0.01", network: NETWORK, payTo: PAY_TO } },
  },
  till,
);
app.get("/buy", async (request, reply) => {
  const { item } = request.query;
  if (!Object.hasOwn(menu, item)) return reply.code(400).send({ error: "not on the menu" });
  return { item, text: await menu[item]() };
});

await app.listen({ port: PORT, host: "127.0.0.1" });
