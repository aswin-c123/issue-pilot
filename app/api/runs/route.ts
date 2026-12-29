import { claudeLogin } from "@/lib/agent/login";
import { runManager } from "@/lib/agent/runs";
import { UserError } from "@/lib/errors";
import { answer, isNumber, isRepo } from "@/lib/http";

/** All runs, newest first. */
export async function GET() {
  return answer(() => ({ runs: runManager().list(), hasLogin: claudeLogin() !== null })); // says whether a login exists, never what it is
}

/** Start a run. Answers at once; the work continues in the background. */
export async function POST(req: Request) {
  const data = await req.json().catch(() => null);
  return answer(() => {
    if (!isRepo(data?.repo) || !isNumber(data.number)) throw new UserError("That issue is not valid.");
    if (!claudeLogin()) throw new UserError("Add your Claude token or API key to .env.local first.");
    const detail = typeof data.detail === "string" ? data.detail.trim().slice(0, 5000) : "";
    return runManager().start(data.repo, data.number, detail);
  });
}

const ACTIONS = ["stop", "discard", "submit", "merge", "sync"] as const;

/** Act on an existing run: stop it, discard it, open or merge its pull request, or compare it with GitHub. */
export async function PATCH(req: Request) {
  const data = await req.json().catch(() => null);
  return answer(async () => {
    const action = ACTIONS.find((a) => a === data?.action);
    if (!action) throw new UserError("That action is not valid.");
    await runManager()[action](data.id);
    return { ok: true };
  });
}
