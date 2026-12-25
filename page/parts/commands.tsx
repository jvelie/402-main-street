import { Copy } from "./copy";
import { type Lot, REPO } from "../street";

// What to type to open a shop on a lot.
export function Commands({ lot }: { lot: Lot }) {
  const commands = `git clone ${REPO}
cd 402-main-street
go run . open ${lot.slug} your-github-name
go run . visit ${lot.slug}`;
  return (
    <figure className="code">
      <figcaption>
        Open the {lot.name} shop
        <Copy text={commands} />
      </figcaption>
      <pre>{commands}</pre>
    </figure>
  );
}
