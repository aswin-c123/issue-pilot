import { UserError } from "@/lib/errors";
import { createIssue, getOverview, setIssueOpen } from "@/lib/github";
import { answer, isNumber, isRepo } from "@/lib/http";

// The browser calls these functions at /api/issues. They run on the server.

/** Read: all repos and issues. */
export async function GET() {
  return answer(getOverview);
}

/** Create a new issue. */
export async function POST(req: Request) {
  const data = await req.json().catch(() => null);
  return answer(() => {
    if (!isRepo(data?.repo)) throw new UserError("Choose a repository.");
    if (typeof data.title !== "string" || !data.title.trim()) throw new UserError("Give the issue a title.");
    return createIssue({ repo: data.repo, title: data.title.trim(), body: typeof data.body === "string" ? data.body : "" });
  });
}

/** Update: close or reopen an issue. */
export async function PATCH(req: Request) {
  const data = await req.json().catch(() => null);
  return answer(() => {
    if (!isRepo(data?.repo) || !isNumber(data.number) || typeof data.open !== "boolean") throw new UserError("That issue is not valid.");
    return setIssueOpen(data.repo, data.number, data.open);
  });
}
