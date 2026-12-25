import Link from "next/link";
import { House } from "../parts/house";
import { EmptyLot } from "../parts/lot";
import { Reason } from "../parts/reason";
import { type Customer, type Lot, type Shop, day, happy, REPO, street } from "../street";

export default async function Home() {
  const { customers, shops, lots } = await street();
  const last = shops.map((shop) => shop.date ?? "").reduce((a, b) => (a > b ? a : b), "");
  return (
    <main>
      <section className="intro">
        <h1>The same one&#8209;cent shop, in every web framework</h1>
        <p>
          With <a href="https://www.x402.org">x402</a>, a web shop can charge a single cent, without accounts or cards.
          The customer&rsquo;s program pays it in USDC, a digital dollar. Find your framework, copy a small shop that
          works, and build your own from there.
        </p>
      </section>

      <ul className="street" aria-label="Shops">
        {shops.map((shop) => (
          <li key={shop.slug}>
            <Link href={`/${shop.slug}/`}>
              <House shop={shop} customers={customers} />
              <span className="hidden">{shop.name}, </span>
              <span className="plate">
                {shop.language}{" "}
                {shop.date ? (
                  <>
                    <b>
                      {happy(shop)}/{customers.length}
                    </b>
                    <span className="hidden"> customers left happy</span>
                  </>
                ) : (
                  <b>not visited</b>
                )}
              </span>
            </Link>
          </li>
        ))}
        <li className="vacant">
          <a href="#open">
            <span aria-hidden="true">
              {lots.map((lot) => (
                <EmptyLot key={lot.slug} name={lot.name} />
              ))}
            </span>
            <span className="plate">{lots.length} empty lots</span>
          </a>
        </li>
      </ul>
      <p className="legend">
        Every window is a customer. <i className="lit" /> left happy, <i className="dark" /> not yet.
        {last && ` The last visit was on ${day(last)}.`}
      </p>

      <Customers customers={customers} />
      <Open lots={lots} />
      <Jobs shops={shops} customers={customers} />
    </main>
  );
}

function Customers({ customers }: { customers: Customer[] }) {
  const groups = [...new Set(customers.map((customer) => customer.group))];
  return (
    <section id="customers">
      <h2>Who comes to visit</h2>
      <p>
        The same {customers.length} customers go into every shop. They are honest, but some of them have bad luck, and
        that is where money gets lost. When all of them are happy, an inspector comes and tries to cheat: two things for
        one payment, or one for none.
      </p>
      {groups.map((group) => (
        <div key={group} className="group">
          <h3>{group}</h3>
          <dl>
            {customers
              .filter((customer) => customer.group === group)
              .map((customer) => (
                <div key={customer.id}>
                  <dt>{customer.name}</dt>
                  <dd>
                    {customer.story} <em>Wants {customer.wants}.</em>{" "}
                    {customer.rule && (
                      <a href={customer.rule}>
                        What x402 says<span className="hidden"> about it: {customer.name}</span>
                      </a>
                    )}
                  </dd>
                </div>
              ))}
          </dl>
        </div>
      ))}
    </section>
  );
}

function Open({ lots }: { lots: Lot[] }) {
  const languages = Map.groupBy(lots, (lot) => lot.language);
  return (
    <section id="open">
      <h2>Open a shop</h2>
      <p>
        Is your framework missing? You know it better than we do. Copy the shop next door, change it until all customers
        leave happy, and send a pull request. A machine sends the same customers in, and if they are happy, your shop
        opens with your name on it.
      </p>
      <h3>Empty lots</h3>
      <dl className="lots">
        {[...languages].map(([language, places]) => (
          <div key={language}>
            <dt>{language}</dt>
            <dd>
              {places.map((lot) => (
                <Link key={lot.slug} href={`/${lot.slug}/`}>
                  {lot.name}
                </Link>
              ))}
            </dd>
          </div>
        ))}
      </dl>
      <p>
        Something else is fine too, as long as it can answer a web request.{" "}
        <a href={`${REPO}/blob/main/CONTRIBUTING.md`}>How to open a shop</a>
      </p>
    </section>
  );
}

function Jobs({ shops, customers }: { shops: Shop[]; customers: Customer[] }) {
  const open = shops.filter((shop) => Object.keys(shop.unhappy ?? {}).length > 0);
  if (open.length === 0) return null;
  const name = new Map(customers.map((customer) => [customer.id, customer.name]));
  return (
    <section id="jobs">
      <h2>Or make one more customer happy</h2>
      <p>
        These shops work, but some customers still leave unhappy. Each of them is a small job, and the answer is already
        in a shop next door.
      </p>
      <div className="jobs">
        {open.map((shop) => (
          <article key={shop.slug}>
            <h3>
              <Link href={`/${shop.slug}/`}>{shop.name}</Link>
            </h3>
            <ul>
              {[...Map.groupBy(Object.entries(shop.unhappy ?? {}), ([, why]) => why)].map(([why, who]) => (
                <li key={why}>
                  <b>{who.map(([id]) => name.get(id)).join(", ")}.</b> <Reason text={why} />
                </li>
              ))}
            </ul>
          </article>
        ))}
      </div>
    </section>
  );
}
