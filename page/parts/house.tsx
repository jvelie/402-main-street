import type { Customer, Shop } from "../street";

const WALLS = ["#8c4a43", "#a9824f", "#5c7056", "#536580", "#6f4f70", "#a3603f", "#7d7c76", "#40706f"];
const AWNINGS: Record<string, string> = {
  JavaScript: "#e9c23c",
  Python: "#4f8fd0",
  Go: "#3fb6cf",
  Ruby: "#d0473f",
  PHP: "#8a8fd6",
  "C#": "#8f63c9",
  Rust: "#dd7a3c",
  Elixir: "#9a6bb8",
  Java: "#d9643a",
  Kotlin: "#b377e0",
};

const NIGHT = "#232c4b";
const LIT = { fill: "#ffd27a", stroke: "#b98235" };
const DARK = { fill: "#2c3558", stroke: "#46507c" };
export const SIGN = {
  fontFamily: "Barlow Condensed, sans-serif",
  fontWeight: 600,
  fontSize: 17,
  letterSpacing: "0.02em",
};

const WINDOW = { width: 16, height: 14 };
const FLOOR = 23;
const GROUND = 66;
const ROOF = 30;

function size(shop: Shop, customers: Customer[]) {
  const columns = hash(shop.slug) % 5 < 2 ? 6 : 3;
  const rows = Math.ceil(customers.length / columns);
  return { columns, width: columns === 6 ? 178 : 112, height: ROOF + rows * FLOOR + GROUND };
}

export const houseWidth = (shop: Shop, customers: Customer[]) => size(shop, customers).width + 12;

// A house has one window for every customer, in the order of their visits. In a picture it stands with its left foot at x, y.
export function House({ shop, customers, x, y = 0 }: { shop: Shop; customers: Customer[]; x?: number; y?: number }) {
  const { columns, width, height } = size(shop, customers);
  const looks = hash(shop.slug);
  const wall = WALLS[looks % WALLS.length]!;
  const awning = AWNINGS[shop.language] ?? "#c9ced6";
  const gap = (width - 28 - columns * WINDOW.width) / (columns - 1);
  const top = height - GROUND;
  const visits = new Map((shop.visits ?? []).map((visit) => [visit.customer, visit]));
  const place = x === undefined ? {} : { x, y: y - height };

  return (
    <svg {...place} width={width + 12} height={height} viewBox={`-6 0 ${width + 12} ${height}`} aria-hidden="true">
      <Roof kind={looks % 3} width={width} wall={wall} />
      <rect y={ROOF} width={width} height={height - ROOF} fill={wall} />
      {customers.map((customer, i) => {
        const happy = visits.get(customer.id)?.happy;
        const { fill, stroke } = happy ? LIT : DARK;
        const left = 14 + (i % columns) * (WINDOW.width + gap);
        const above = ROOF + 7 + Math.floor(i / columns) * FLOOR;
        return (
          <g key={customer.id}>
            <title>{`${customer.name}: ${happy ? "happy" : "not happy yet"}`}</title>
            <rect x={left} y={above} {...WINDOW} rx="1" fill={fill} />
            <path
              d={`M${left + WINDOW.width / 2} ${above}v${WINDOW.height}M${left} ${above + 6}h${WINDOW.width}`}
              stroke={stroke}
            />
          </g>
        );
      })}
      <rect y={top} width={width} height="21" fill="#141b33" />
      <text
        {...SIGN}
        x={width / 2}
        y={top + 15.5}
        textAnchor="middle"
        textLength={shop.name.length > 13 ? width - 12 : undefined}
        fill="#fff"
      >
        {shop.name}
      </text>
      <rect x="12" y={top + 34} width={width - 50} height="24" rx="1" fill="#ffe3a6" />
      <rect x={width - 30} y={top + 30} width="18" height="36" rx="1" fill={NIGHT} />
      <Awning y={top + 21} width={width} color={awning} />
    </svg>
  );
}

function Roof({ kind, width, wall }: { kind: number; width: number; wall: string }) {
  if (kind === 0) {
    return (
      <g>
        <path d={`M0 ${ROOF + 1}L${width / 2} 2L${width} ${ROOF + 1}z`} fill={wall} />
        <path
          d={`M-5 ${ROOF + 2}L${width / 2} 1L${width + 5} ${ROOF + 2}`}
          fill="none"
          stroke={NIGHT}
          strokeWidth="5"
        />
      </g>
    );
  }
  if (kind === 1) {
    const step = width / 7;
    return <path d={`M0 ${ROOF + 1}v-9h${step}v-8h${step}v-8h${step * 3}v8h${step}v8h${step}v9z`} fill={wall} />;
  }
  return (
    <g>
      <rect x={width - 30} y="6" width="12" height="20" fill={wall} />
      <rect x="-4" y={ROOF - 7} width={width + 8} height="8" fill={NIGHT} />
      <path d={`M2 ${ROOF + 4}h${width - 4}`} stroke={NIGHT} strokeWidth="4" strokeDasharray="4 6" />
    </g>
  );
}

function Awning({ y, width, color }: { y: number; width: number; color: string }) {
  const stripes = Math.round(width / 14);
  const stripe = (width + 6) / stripes;
  return (
    <g>
      {Array.from({ length: stripes }, (_, i) => (
        <path
          key={i}
          d={`M${-3 + i * stripe} ${y}h${stripe}v9a${stripe / 2} 4 0 0 1 ${-stripe} 0z`}
          fill={i % 2 ? "#f4f1ea" : color}
        />
      ))}
    </g>
  );
}

// The same shop always gets the same house.
function hash(text: string) {
  let h = 7;
  for (const letter of text) h = (h * 31 + letter.charCodeAt(0)) >>> 0;
  return h;
}
