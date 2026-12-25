import { SIGN } from "./house";

export const LOT = { width: 118, height: 110 };

// A lot where nobody has opened a shop yet. In a picture its left corner is at x, y.
export function EmptyLot({ name, x, y = 0 }: { name: string; x?: number; y?: number }) {
  const small = name.length > 11;
  const place = x === undefined ? {} : { x, y: y - LOT.height };
  return (
    <svg {...place} {...LOT} viewBox={`0 0 ${LOT.width} ${LOT.height}`} aria-hidden="true">
      <path d="M59 40v70" stroke="#7b6248" strokeWidth="6" />
      <rect x="5" y="8" width="108" height="44" rx="2" fill="#e9e4d6" />
      <text {...SIGN} x="59" y={small ? 27 : 28} textAnchor="middle" fontSize={small ? 14 : 18} fill="#1a2140">
        {name}
      </text>
      <text x="59" y="44" textAnchor="middle" fontFamily="Barlow, sans-serif" fontSize="13" fill="#5a5340">
        your shop here
      </text>
      <path d="M0 84h118M0 98h118" stroke="#59638c" strokeWidth="4" />
      <path d="M8 110V78M32 110V78M86 110V78M110 110V78" stroke="#59638c" strokeWidth="7" />
    </svg>
  );
}
