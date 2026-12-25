import { readFile } from "node:fs/promises";
import path from "node:path";

// What "mainstreet list -json visits/street.json" writes.
type Street = { customers: Customer[]; inspector: Customer; shops: Sign[]; lots: Lot[] };
export type Customer = { id: string; group: string; name: string; story: string; wants: string; rule?: string };
export type Lot = { slug: string; name: string; language: string; from: string };
type Sign = {
  slug: string;
  name: string;
  language: string;
  made: "official" | "community" | "by hand";
  x402?: string;
  keeper: string;
  code: string;
  image: string;
  install?: string[];
  start: string[];
  env?: Record<string, string>;
  unhappy?: Record<string, string>;
  files: Record<string, string>;
};

// What "mainstreet visit -json visits" writes about a shop. There is no such file if nobody could visit it.
type Day = {
  date: string;
  visits: Visit[] | null; // null if the shop didn't open
  inspection?: Visit; // only if all customers left happy
  closed?: string; // why it didn't open
};
export type Line = { at: number; who: string; said: string }; // at is in nanoseconds
export type Visit = { customer: string; happy: boolean; problem?: string; talk: Line[] };

export type Shop = Sign & { date?: string; visits: Visit[]; inspection?: Visit; closed?: string };

export const REPO = "https://github.com/jvelie/402-main-street";

export async function street() {
  const plan = await read<Street>("street");
  if (!plan) throw new Error("there is no visits/street.json, see page/README.md");
  const shops = await Promise.all(
    plan.shops.map(async (sign): Promise<Shop> => {
      // This file comes from the computer where the shop was running, so it only gets to say how the visit went.
      const { date, visits, inspection, closed } = (await read<Day>(sign.slug)) ?? {};
      return { ...sign, date, visits: visits ?? [], inspection, closed };
    }),
  );
  // The shops that make everybody happy come first, then the alphabet decides.
  shops.sort((a, b) => happy(b) - happy(a) || a.name.localeCompare(b.name));
  return { ...plan, shops };
}

async function read<File>(name: string): Promise<File | undefined> {
  try {
    return JSON.parse(await readFile(path.join(process.cwd(), "..", "visits", `${name}.json`), "utf8"));
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return undefined;
    throw error;
  }
}

export const happy = (shop: Shop) => shop.visits.filter((visit) => visit.happy).length;

export const day = (date: string) =>
  new Date(date).toLocaleDateString("en-GB", { day: "numeric", month: "long", year: "numeric", timeZone: "UTC" });

export const kit = (shop: Shop) =>
  shop.made === "by hand" ? "by hand, without an x402 package" : `with the ${shop.made} ${shop.x402} package`;
