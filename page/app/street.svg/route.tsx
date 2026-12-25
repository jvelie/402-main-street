import { readFile } from "node:fs/promises";
import { House, houseWidth } from "../../parts/house";
import { EmptyLot, LOT } from "../../parts/lot";
import { street } from "../../street";

export const dynamic = "force-static";

const WIDTH = 1240;
const ROW = 285;
const SKY = 262;
const GAP = 14;

// The street as one picture, for the README. It can't load anything, so it brings its own letters.
export async function GET() {
  const { shops, lots, customers } = await street();
  const letters = await Promise.all([font("barlow-condensed", 600), font("barlow", 400)]);

  let x = GAP;
  let row = 1;
  const houses = shops.map((shop) => {
    const width = houseWidth(shop, customers);
    if (x + width > WIDTH) {
      x = GAP;
      row++;
    }
    const place = { x, y: row * ROW - ROW + SKY };
    x += width + GAP;
    return <House key={shop.slug} shop={shop} customers={customers} {...place} />;
  });
  const left = Math.floor((WIDTH - x) / (LOT.width + GAP));

  const { renderToStaticMarkup } = await import("react-dom/server");
  const picture = renderToStaticMarkup(
    <svg xmlns="http://www.w3.org/2000/svg" width={WIDTH} height={row * ROW} viewBox={`0 0 ${WIDTH} ${row * ROW}`}>
      <style>{letters.join("")}</style>
      <linearGradient id="sky" x2="0" y2="1">
        <stop stopColor="#161c38" />
        <stop offset=".75" stopColor="#2b3663" />
        <stop offset="1" stopColor="#4a4d7c" />
      </linearGradient>
      {Array.from({ length: row }, (_, i) => (
        <g key={i}>
          <rect y={i * ROW} width={WIDTH} height={SKY} fill="url(#sky)" />
          <rect y={i * ROW + SKY} width={WIDTH} height={ROW - SKY} fill="#454c72" />
          <rect y={i * ROW + SKY} width={WIDTH} height="5" fill="#6b7296" />
        </g>
      ))}
      {houses}
      {lots.slice(0, left).map((lot, i) => (
        <EmptyLot key={lot.slug} name={lot.name} x={x + i * (LOT.width + GAP)} y={row * ROW - ROW + SKY} />
      ))}
    </svg>,
  );
  return new Response(picture, { headers: { "Content-Type": "image/svg+xml" } });
}

async function font(name: string, weight: number) {
  const file = await readFile(`node_modules/@fontsource/${name}/files/${name}-latin-${weight}-normal.woff2`, "base64");
  const family = name === "barlow" ? "Barlow" : "Barlow Condensed";
  return `@font-face{font-family:"${family}";font-weight:${weight};src:url(data:font/woff2;base64,${file})}`;
}
