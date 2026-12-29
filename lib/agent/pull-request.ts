import "server-only";
import { UserError } from "../errors";
import { createPullRequest } from "../github";
import type { Run } from "../types";
import { commitAndPush } from "./workspace";

/** Sends the changes to a new branch on GitHub and opens a pull request. */
export async function submit(run: Run, signal?: AbortSignal) {
  const { branch, base, sha } = await commitAndPush(run, signal).catch((e) => {
    if (signal?.aborted) throw e;
    console.error(e);
    if (/workflow/.test(String(e.stderr))) throw new UserError("The change edits a GitHub Actions workflow, and your GitHub login may not push those.");
    throw new UserError("GitHub did not accept the changes. Check that you can push to this repository.");
  });
  const checks = run.checks === "passed" ? "The project's checks passed." : run.checks === "failed" ? "**The project's checks failed.**" : "No checks were run.";
  const body = `${plain(run.message)}\n\n${checks}\n\nFixes #${run.number}\n\nWritten by an AI agent through IssuePilot. Review it before merging.`;
  return { ...(await createPullRequest(run.repo, { title: `Fix #${run.number}: ${run.title}`.slice(0, 250), head: branch, base, body })), sha };
}

/** The agent's text must not notify people or link to other issues, so break up "@name" and "#1". */
const plain = (text: string) => text.replace(/[@#]/g, "$&\u200b");
