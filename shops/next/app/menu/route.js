import { menu } from "../../menu";

export const GET = () => Response.json(Object.keys(menu));
