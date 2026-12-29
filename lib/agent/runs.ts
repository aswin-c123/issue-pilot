import "server-only";
import path from "node:path";
import { getIssue, getPullRequest, mergePullRequest, setIssueOpen } from "../github";
import { fix, verify } from "./agent";
import { runChecks } from "./checks";
import { submit } from "./pull-request";
import { createRunManager } from "./run-manager";
import { DATA_DIR, prepare, readDiff, removeCopy, undoCheckChanges } from "./workspace";

// One manager for the whole app. It lives on globalThis, so a code reload during development keeps the active run.
const store = globalThis as typeof globalThis & { runManager?: ReturnType<typeof createRunManager> };

export const runManager = () =>
  (store.runManager ??= createRunManager({
    getIssue, prepare, readDiff, removeCopy, undoCheckChanges, verify, fix, runChecks, submit, getPullRequest, mergePullRequest,
    closeIssue: (repo, number) => setIssueOpen(repo, number, false),
  }, path.join(DATA_DIR, "runs.json")));
