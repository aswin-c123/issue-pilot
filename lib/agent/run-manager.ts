import { randomUUID } from "node:crypto";
import { mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import path from "node:path";
import { UserError } from "../errors.ts";
import type { Issue, Run } from "../types.ts";
import type * as agent from "./agent.ts";
import type { runChecks } from "./checks.ts";
import type * as workspace from "./workspace.ts";

// The manager. Starts, stops and records runs. It gets its helpers from outside,
// so the tests can use pretend ones that cost nothing.

export type Helpers = {
  getIssue: (repo: string, number: number) => Promise<Issue>;
  prepare: typeof workspace.prepare;
  readDiff: typeof workspace.readDiff;
  removeCopy: typeof workspace.removeCopy;
  verify: typeof agent.verify;
  fix: typeof agent.fix;
  runChecks: typeof runChecks;
  undoCheckChanges: typeof workspace.undoCheckChanges;
  submit: (run: Run, signal?: AbortSignal) => Promise<NonNullable<Run["pr"]>>;
  getPullRequest: (repo: string, number: number) => Promise<"open" | "merged" | "closed">;
  mergePullRequest: (repo: string, number: number, sha: string) => Promise<void>;
  closeIssue: (repo: string, number: number) => Promise<unknown>;
};

const MAX_COST = 2; // US dollars for one run, both passes together
const MAX_TRIES = 3; // the first fix, and up to 2 more if the checks fail
const KEEP_RUNS = 50;
const KEEP_LOG = 200;

export function createRunManager(helpers: Helpers, file: string) {
  let runs = load(file);
  let active: { id: string; controller: AbortController } | null = null;
  const busy = new Set<string>(); // runs with a submit or merge in progress, so a double click does it once

  // A run that was going when the app closed can never finish.
  for (const run of runs) if (run.status === "running") Object.assign(run, { status: "failed", message: "IssuePilot was closed during this run." });

  function update(run: Run, change: Partial<Run>) {
    Object.assign(run, change);
    try {
      mkdirSync(path.dirname(file), { recursive: true });
      writeFileSync(file + ".tmp", JSON.stringify(runs));
      renameSync(file + ".tmp", file); // replace in one move, so a crash cannot leave half a file
    } catch (e) {
      console.error("Could not save the run history:", e);
    }
  }

  function start(repo: string, number: number, detail: string): Run {
    if (active) throw new UserError("The agent is already working on an issue. Wait for it to finish, or stop it.", 409);
    const last = runs.find((r) => r.issueId === `${repo}#${number}`);
    if (last && busy.has(last.id)) throw new UserError("Wait a moment. The last run is still being saved.", 409);
    if (last?.status === "review") throw new UserError("This issue already has a pull request. Merge or close it first.", 409);
    const run: Run = {
      id: randomUUID(), issueId: `${repo}#${number}`, repo, number, title: "", status: "running", step: 0,
      startedAt: new Date().toISOString(), log: [], message: "", plan: "", diff: "", cost: 0,
    };
    const controller = new AbortController();
    active = { id: run.id, controller };
    runs = [run, ...runs].slice(0, KEEP_RUNS);
    update(run, {});
    void work(run, detail, controller.signal).finally(() => { active = null; });
    return run;
  }

  async function work(run: Run, detail: string, signal: AbortSignal) {
    const log = (line: string) => update(run, { log: [...run.log, line].slice(-KEEP_LOG) });
    try {
      const issue = await helpers.getIssue(run.repo, run.number);
      update(run, { title: issue.title });
      if (!issue.open) throw new UserError("This issue is closed. Reopen it first.");
      const folder = await helpers.prepare(run.repo, run.number, signal);
      log("Downloaded the latest code");
      const task = { title: issue.title, body: issue.body, detail };

      update(run, { step: 1 });
      const verdict = await helpers.verify(task, { folder, budget: MAX_COST, signal, log });
      update(run, { cost: verdict.cost, plan: verdict.plan });
      signal.throwIfAborted();
      if (!verdict.clear) return update(run, { status: "stuck", message: verdict.reason });
      log("Verified the issue and made a plan");

      let plan = verdict.plan;
      for (let attempt = 1; attempt <= MAX_TRIES; attempt++) {
        const budget = MAX_COST - run.cost;
        if (budget <= 0) {
          if (attempt === 1) throw new UserError("The run reached its spending limit before it finished.");
          break; // keep the last fix and show that its checks failed
        }
        update(run, { step: 2 });
        const result = await helpers.fix(task, plan, { folder, budget, signal, log });
        update(run, { cost: run.cost + result.cost });
        signal.throwIfAborted();
        if (!result.fixed) return update(run, { status: "stuck", message: result.summary });

        const diff = await helpers.readDiff(folder, signal);
        if (!diff.trim()) throw new UserError("The agent finished without changing any code. Add more detail and try again.");
        update(run, { message: result.summary, diff, step: 3 });

        const checks = await helpers.runChecks(run.repo, folder, signal);
        if (!checks) {
          log("No check command is set for this repository");
          break;
        }
        await helpers.undoCheckChanges(folder, signal);
        log(checks.passed ? "The checks passed" : "The checks failed");
        update(run, { checks: checks.passed ? "passed" : "failed", checkOutput: checks.output });
        if (checks.passed) break;
        plan = `${verdict.plan}\n\nYour first changes are already in the files, but the project's checks then failed. Correct the cause. Their output:\n${checks.output}`;
      }

      if (run.checks === "failed") return update(run, { status: "fixed" }); // you decide what happens next
      update(run, { step: 4 });
      await openPullRequest(run, signal);
    } catch (e) {
      const cost = run.cost + (e instanceof Error && "cost" in e && typeof e.cost === "number" ? e.cost : 0);
      if (signal.aborted) return update(run, { cost, status: "stopped", message: "You stopped this run." });
      if (run.status !== "running") return; // openPullRequest already recorded what went wrong
      if (!(e instanceof UserError)) console.error(e);
      update(run, { cost, status: "failed", message: e instanceof UserError ? e.message : "Something went wrong. See the terminal for details." });
    }
  }

  /** If this fails, the changes stay on this PC and you can try again. */
  async function openPullRequest(run: Run, signal?: AbortSignal) {
    try {
      const pr = await helpers.submit(run, signal);
      update(run, { pr, status: "review", step: 5, log: [...run.log, `Opened pull request #${pr.number}`] });
    } catch (e) {
      if (signal?.aborted) throw e;
      if (!(e instanceof UserError)) console.error(e);
      update(run, { status: "fixed", step: 4, log: [...run.log, `The pull request was not opened. ${e instanceof UserError ? e.message : ""}`] });
      throw e;
    }
    await helpers.removeCopy(run.repo, run.number).catch(console.error); // GitHub has the changes now
  }

  /** Runs one GitHub action at a time for a run in the expected status. */
  async function only(id: string, status: Run["status"], action: (run: Run) => Promise<void>) {
    const run = runs.find((r) => r.id === id);
    if (run?.status !== status) throw new UserError("That is not possible for this run any more.", 409);
    if (busy.has(id)) throw new UserError("Already working on it.", 409);
    busy.add(id);
    try {
      await action(run);
    } finally {
      busy.delete(id);
    }
  }

  /** Opens the pull request after you looked at changes whose checks failed, or after an earlier try failed. */
  const submit = (id: string) => only(id, "fixed", async (run) => {
    if (runs.find((r) => r.issueId === run.issueId) !== run) throw new UserError("A newer run replaced these changes.", 409);
    await openPullRequest(run);
  });

  const merge = (id: string) => only(id, "review", async (run) => {
    await helpers.mergePullRequest(run.repo, run.pr!.number, run.pr!.sha);
    update(run, { status: "merged", step: 6, log: [...run.log, "You merged the pull request"] });
    // GitHub closes the issue by itself because of "Fixes #N". Doing it here too makes sure.
    await helpers.closeIssue(run.repo, run.number).catch(console.error);
  });

  /** Finds out whether the pull request was merged or closed on GitHub. */
  const sync = (id: string) => only(id, "review", async (run) => {
    const state = await helpers.getPullRequest(run.repo, run.pr!.number);
    if (state === "merged") update(run, { status: "merged", step: 6 });
    if (state === "closed") update(run, { status: "discarded", message: "The pull request was closed on GitHub." });
  });

  function stop(id: string) {
    if (active?.id !== id) throw new UserError("That run has already ended.", 409);
    active.controller.abort();
    const run = runs.find((r) => r.id === id);
    if (run) update(run, { message: "Stopping. This can take a few seconds." });
  }

  /** Deletes the changed copy. GitHub was never changed. */
  const discard = (id: string) => only(id, "fixed", async (run) => {
    if (active) throw new UserError("Wait for the agent to finish first.", 409);
    // A newer run of the same issue uses the same folder, so leave that alone.
    if (runs.find((r) => r.issueId === run.issueId) === run) await helpers.removeCopy(run.repo, run.number);
    update(run, { status: "discarded", message: "You discarded these changes.", diff: "" });
  });

  return { list: () => runs, start, stop, discard, submit, merge, sync };
}

function load(file: string): Run[] {
  try {
    return JSON.parse(readFileSync(file, "utf8"));
  } catch (e) {
    if ((e as NodeJS.ErrnoException).code !== "ENOENT") {
      console.error("The run history could not be read. Starting a new one:", e);
      try { renameSync(file, file + ".broken"); } catch {}
    }
    return [];
  }
}
