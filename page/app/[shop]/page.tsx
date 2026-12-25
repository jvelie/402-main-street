import type { Metadata } from "next";
import Link from "next/link";
import { Code } from "../../parts/code";
import { House } from "../../parts/house";
import { Reason } from "../../parts/reason";
import { type Shop, type Visit, day, happy, kit, REPO, street } from "../../street";
import { LotPage } from "./lot";

type Props = { params: Promise<{ shop: string }> };

export const dynamicParams = false;

export async function generateStaticParams() {
  const { shops, lots } = await street();
  return [...shops, ...lots].map(({ slug }) => ({ shop: slug }));
}

async function find({ params }: Props) {
  const [{ shop: slug }, { shops, lots, customers, inspector }] = await Promise.all([params, street()]);
  const lot = lots.find((lot) => lot.slug === slug);
  return { lot, customers, inspector, shop: shops.find((shop) => shop.slug === (lot?.from ?? slug))! };
}

export async function generateMetadata(props: Props): Promise<Metadata> {
  const { shop, lot } = await find(props);
  if (lot) {
    return {
      title: `x402 payments in ${lot.name}`,
      description: `There is no ${lot.name} shop yet. Start from the ${shop.name} shop, and be the first.`,
    };
  }
  return {
    title: `x402 payments in ${shop.name}`,
    description: `A small ${shop.name} shop that takes x402 payments, ${kit(shop)}. Tested with real bad luck, and free to copy.`,
  };
}

export default async function ShopPage(props: Props) {
  const { shop, lot, customers, inspector } = await find(props);
  if (lot) return <LotPage lot={lot} next={shop} customers={customers} />;
  const files = Object.entries(shop.files).sort(
    ([a], [b]) => Number(b === shop.code) - Number(a === shop.code) || a.localeCompare(b),
  );
  const visits = new Map(shop.visits.map((visit) => [visit.customer, visit]));
  return (
    <main className="shop">
      <section className="front">
        <div>
          <h1>x402 payments in {shop.name}</h1>
          <p>
            A small shop that sells jokes for one cent, {kit(shop)}.{" "}
            {!shop.date ? (
              <>The customers couldn&rsquo;t visit it the last time.</>
            ) : shop.closed ? (
              <>On {day(shop.date)}, it didn&rsquo;t open.</>
            ) : (
              <>
                On {day(shop.date)}, {happy(shop)} of {customers.length} customers left happy
                {shop.inspection?.happy && ", and the inspector found nothing wrong"}.
              </>
            )}
          </p>
          <p>
            <a href="#code">Read the code</a>, <a href="#run">run it</a>, or{" "}
            <a href="#visits">see how the customers were treated</a>. Kept by{" "}
            <a href={`https://github.com/${shop.keeper}`}>{shop.keeper}</a>.
          </p>
        </div>
        <div className="street">
          <House shop={shop} customers={customers} />
        </div>
      </section>

      {shop.closed && (
        <section>
          <h2>Why it didn&rsquo;t open</h2>
          <pre className="talk">{shop.closed}</pre>
        </section>
      )}

      <section id="code">
        <h2>The code</h2>
        {files.map(([name, text]) => (
          <Code key={name} name={name} text={text} />
        ))}
        <p>
          <a href={`${REPO}/tree/main/shops/${shop.slug}`}>All files on GitHub</a>
        </p>
      </section>

      <Run shop={shop} />

      <section id="visits">
        <h2>How the customers were treated</h2>
        <ul className="visits">
          {customers.map((customer) => {
            const visit = visits.get(customer.id);
            return (
              <li key={customer.id}>
                <i className={visit?.happy ? "lit" : "dark"} />
                <details>
                  <summary>
                    <b>{customer.name}</b>{" "}
                    {!visit ? (
                      "couldn\u2019t come."
                    ) : visit.happy ? (
                      "left happy."
                    ) : (
                      <Reason text={shop.unhappy?.[customer.id] ?? "didn\u2019t leave happy."} />
                    )}
                  </summary>
                  <p>
                    {customer.story} Wants {customer.wants}.
                  </p>
                  {visit && <Talk visit={visit} />}
                </details>
              </li>
            );
          })}
          {shop.inspection && (
            <li>
              <i className={shop.inspection.happy ? "lit" : "dark"} />
              <details>
                <summary>
                  <b>The inspector</b>{" "}
                  {shop.inspection.happy ? (
                    "found nothing wrong."
                  ) : (
                    <Reason text={shop.unhappy?.inspector ?? "found something."} />
                  )}
                </summary>
                <p>{inspector.story}</p>
                <Talk visit={shop.inspection} />
              </details>
            </li>
          )}
        </ul>
        <p>
          Did something else happen to a customer of yours?{" "}
          <a href={`${REPO}/issues/new/choose`}>Tell us about them.</a>
        </p>
      </section>
    </main>
  );
}

function Talk({ visit }: { visit: Visit }) {
  return (
    <table className="talk">
      <tbody>
        {visit.talk.map((line, i) => (
          <tr key={i}>
            <td>{(line.at / 1e9).toFixed(2)} s</td>
            <th scope="row">{line.who}</th>
            <td>{line.said}</td>
          </tr>
        ))}
        {visit.problem && (
          <tr>
            <td />
            <th scope="row">customer</th>
            <td>is unhappy: {visit.problem}</td>
          </tr>
        )}
      </tbody>
    </table>
  );
}

function Run({ shop }: { shop: Shop }) {
  const unhappy = Object.keys(shop.unhappy ?? {}).length;
  const plug = Object.values(shop.files).some((text) => text.includes(":loopback"));
  const commands = [shop.install, shop.start]
    .filter((command) => command !== undefined)
    .map((command) => command.join(" ").replaceAll("{port}", "4020"));
  return (
    <section id="run">
      <h2>Run it</h2>
      <pre>{commands.join("\n")}</pre>
      <p>The shop reads these environment variables:</p>
      <dl className="settings">
        <div>
          <dt>PORT</dt>
          <dd>
            where it listens, for example <code>4020</code>
          </dd>
        </div>
        <div>
          <dt>PAY_TO</dt>
          <dd>the address of your wallet, where the cents arrive as USDC, a digital dollar</dd>
        </div>
        <div>
          <dt>NETWORK</dt>
          <dd>
            <code>eip155:84532</code> is Base Sepolia, a network with play money
          </dd>
        </div>
        <div>
          <dt>FACILITATOR_URL</dt>
          <dd>
            who checks and collects the payments: <code>https://x402.org/facilitator</code> is free for play money
          </dd>
        </div>
        {Object.entries(shop.env ?? {}).map(([name, value]) => (
          <div key={name}>
            <dt>{name}</dt>
            <dd>
              <code>{value}</code>
            </dd>
          </div>
        ))}
      </dl>
      {unhappy > 0 && (
        <p>
          <b>Not ready for real money:</b> {unhappy} customers still leave this shop unhappy. When a connection breaks,
          some of them pay for nothing, or pay twice.
        </p>
      )}
      <p>
        For real money on Base, set NETWORK to <code>eip155:8453</code> and FACILITATOR_URL to a{" "}
        <a href="https://docs.x402.org/dev-tools/facilitators">provider for real payments</a>. Take one that
        doesn&rsquo;t need a key, because the shop doesn&rsquo;t send any.
        {shop.made === "by hand" && (
          <>
            {" "}
            This shop is made by hand, so you also have to change the coin in the code: on Base, USDC has the address{" "}
            <code>0x833589fCD6eDb6E08f4c7C32D4f71b54bdA02913</code> and signs with the name <code>USD Coin</code>.
          </>
        )}{" "}
        Start with small amounts.
      </p>
      <p>
        The shop only listens on your own computer. On a server, replace{" "}
        <code>{plug ? "ip: :loopback" : "127.0.0.1"}</code> with <code>{plug ? "ip: :any" : "0.0.0.0"}</code>.
      </p>
    </section>
  );
}
