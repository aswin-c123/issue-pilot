import "server-only";
import { UserError } from "./errors";

// Small helpers shared by our API routes.

const REPO = /^[A-Za-z0-9-]+\/(?!\.{1,2}$)[A-Za-z0-9._-]+$/; // "owner/repo"
export const isRepo = (value: unknown): value is string => typeof value === "string" && REPO.test(value);
export const isNumber = (value: unknown): value is number => Number.isInteger(value) && (value as number) > 0;

export async function answer(work: () => unknown) {
  try {
    return Response.json(await work(), { headers: { "cache-control": "no-store" } });
  } catch (e) {
    if (e instanceof UserError) return Response.json({ error: e.message }, { status: e.status });
    console.error(e);
    return Response.json({ error: "Something went wrong in IssuePilot. See the terminal for details." }, { status: 500 });
  }
}
