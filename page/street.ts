import { readdir, readFile } from "node:fs/promises";
import path from "node:path";

// What "mainstreet visit -json visits/all.json all" writes. There can be a file for every shop, too.
type Walk = { date: string; customers: Customer[]; shops: Omit<Shop, "date">[]; lots: Lot[] };
export type Customer = { id: string; group: string; name: string; story: string; wants: string; rule?: string };
export type Line = { at: number; who: string; said: string }; // at is in nanoseconds
export type Visit = { customer: string; happy: boolean; problem?: string; talk: Line[] };
export type Lot = { slug: string; name: string; language: string; from: string };
export type Shop = {
  date: string; // of the visit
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
  visits: Visit[] | null; // null if the shop didn't open
  inspection?: Visit; // only if all customers left happy
  closed?: string;
};

export const REPO = "https://github.com/jvelie/402-main-street";

export async function street() {
  const folder = path.join(process.cwd(), "..", "visits");
  const files = (await readdir(folder)).filter((file) => file.endsWith(".json"));
  const walks: Walk[] = await Promise.all(
    files.map(async (file) => JSON.parse(await readFile(path.join(folder, file), "utf8"))),
  );
  walks.sort((a, b) => b.date.localeCompare(a.date));
  const newest = walks[0];
  if (!newest) throw new Error("nobody has visited the street yet, see page/README.md");

  const shops: Shop[] = walks.flatMap(({ date, shops }) => shops.map((shop) => ({ ...shop, date })));
  // The shops that make everybody happy come first, then the alphabet decides.
  shops.sort((a, b) => happy(b) - happy(a) || a.name.localeCompare(b.name));
  return { date: newest.date, customers: newest.customers, lots: newest.lots, shops };
}

export const happy = (shop: Shop) => (shop.visits ?? []).filter((visit) => visit.happy).length;

export const day = (date: string) =>
  new Date(date).toLocaleDateString("en-GB", { day: "numeric", month: "long", year: "numeric", timeZone: "UTC" });

export const kit = (shop: Shop) =>
  shop.made === "by hand" ? "by hand, without an x402 package" : `with the ${shop.made} ${shop.x402} package`;
