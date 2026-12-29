import "server-only";
import path from "node:path";
import { getIssue, getPullRequest, mergePullRequest, setIssueOpen } from "../github";
import { fix, verify } from "./agent";
import { runChecks } from "./checks";
import { submit } from "./pull-request";
import { createRunManager, type Helpers } from "./run-manager";
import { DATA_DIR, prepare, readDiff, removeCopy, undoCheckChanges } from "./workspace";

// One manager for the whole app. It lives on globalThis, so a code reload during development keeps the active run.
const store = globalThis as typeof globalThis & { helpers?: Helpers; runManager?: ReturnType<typeof createRunManager> };

// The same object is updated on every reload, so the manager never keeps using old code.
const helpers = Object.assign((store.helpers ??= {} as Helpers), {
  getIssue, prepare, readDiff, removeCopy, undoCheckChanges, verify, fix, runChecks, submit, getPullRequest, mergePullRequest,
  closeIssue: (repo: string, number: number) => setIssueOpen(repo, number, false),
} satisfies Helpers);

export const runManager = () => (store.runManager ??= createRunManager(helpers, path.join(DATA_DIR, "runs.json")));
