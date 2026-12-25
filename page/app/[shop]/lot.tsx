import Link from "next/link";
import { Commands } from "../../parts/commands";
import { EmptyLot } from "../../parts/lot";
import { type Customer, type Lot, type Shop, happy, REPO } from "../../street";

export function LotPage({ lot, next, customers }: { lot: Lot; next: Shop; customers: Customer[] }) {
  return (
    <main className="shop">
      <section className="front">
        <div>
          <h1>x402 payments in {lot.name}</h1>
          <p>
            There is no {lot.name} shop yet. The closest one is <Link href={`/${next.slug}/`}>{next.name}</Link> (
            {next.language}){next.date && `, where ${happy(next)} of ${customers.length} customers leave happy`}. Copy
            that one for your own project, or be the one who opens this shop for everybody after you.
          </p>
        </div>
        <div className="street">
          <EmptyLot name={lot.name} />
        </div>
      </section>
      <section>
        <h2>Open this shop</h2>
        <Commands lot={lot} />
        <ol>
          <li>
            The new shop starts as a copy of the {next.name} shop. Rewrite it the way {lot.name} people like it, and
            keep the menu: a joke, a poem and a song.
          </li>
          <li>
            Let the <Link href="/#customers">customers</Link> in as often as you like. They say what they are missing,
            and they don&rsquo;t need real money.
          </li>
          <li>
            When they leave happy, send a pull request. A machine sends in the same customers, and then your shop opens
            with your name on it.
          </li>
        </ol>
        <p>
          The customers are written in Go. If you don&rsquo;t have it, take the{" "}
          <a href={`${REPO}/releases/latest`}>finished program</a>.{" "}
          <a href={`${REPO}/blob/main/CONTRIBUTING.md`}>More help</a>
        </p>
      </section>
    </main>
  );
}
