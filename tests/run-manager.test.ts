import assert from "node:assert/strict";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { test } from "node:test";
import { UserError } from "../lib/errors.ts";
import { createRunManager, type Helpers } from "../lib/agent/run-manager.ts";

const newFile = () => path.join(mkdtempSync(path.join(tmpdir(), "runs-")), "runs.json");
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

function setup(change: Partial<Helpers> = {}, file = newFile()) {
  const removed: string[] = [];
  const helpers: Helpers = {
    getIssue: async (repo, number) => ({ id: `${repo}#${number}`, repo, number, title: "Bug", body: "Text", open: true, author: "a", labels: [], createdAt: "", url: "" }),
    prepare: async () => "folder",
    readDiff: async () => "+new line",
    removeCopy: async (repo, number) => void removed.push(`${repo}#${number}`),
    verify: async () => ({ clear: true, reason: "ok", plan: "the plan", cost: 0.5 }),
    fix: async () => ({ fixed: true, summary: "Done", cost: 0.25 }),
    runChecks: async () => null,
    undoCheckChanges: async () => {},
    submit: async () => ({ number: 7, url: "u", sha: "abc" }),
    getPullRequest: async () => "open",
    mergePullRequest: async () => {},
    closeIssue: async () => {},
    ...change,
  };
  return { manager: createRunManager(helpers, file), removed, file };
}

async function finish(manager: ReturnType<typeof createRunManager>) {
  for (let i = 0; i < 100 && manager.list()[0].status === "running"; i++) await sleep(5);
  await sleep(1);
  return manager.list()[0];
}

test("a clear issue is verified, then fixed with the plan and the remaining budget", async () => {
  let seen: unknown[] = [];
  const { manager, removed } = setup({ fix: async (_task, plan, limits) => { seen = [plan, limits.budget]; return { fixed: true, summary: "Done", cost: 0.25 }; } });
  const { id } = manager.start("me/app", 1, "");
  const run = await finish(manager);
  assert.deepEqual([run.status, run.step, run.cost, run.diff, run.title, run.pr?.number], ["review", 5, 0.75, "+new line", "Bug", 7]);
  assert.deepEqual(seen, ["the plan", 1.5]);
  assert.deepEqual(removed, ["me/app#1"]); // the copy is not needed after the pull request
  assert.throws(() => manager.start("me/app", 1, ""), /already has a pull request/);
  await assert.rejects(manager.discard(id), UserError);
});

test("an unclear issue never reaches the fix pass", async () => {
  const { manager } = setup({ verify: async () => ({ clear: false, reason: "Which page?", plan: "", cost: 0.1 }), fix: async () => assert.fail("must not run") });
  manager.start("me/app", 1, "");
  const run = await finish(manager);
  assert.deepEqual([run.status, run.message, run.step], ["stuck", "Which page?", 1]);
});

test("only one run at a time, and Stop ends it", async () => {
  const { manager } = setup({ verify: (_t, { signal }) => new Promise((_, reject) => signal.addEventListener("abort", () => reject(new Error("aborted")))) });
  const { id } = manager.start("me/app", 1, "");
  assert.throws(() => manager.start("me/app", 2, ""), UserError);
  await sleep(10);
  manager.stop(id);
  assert.equal((await finish(manager)).status, "stopped");
  assert.throws(() => manager.stop(id), UserError);
  const second = manager.start("me/app", 2, "");
  await sleep(10);
  manager.stop(second.id);
  assert.equal((await finish(manager)).status, "stopped");
});

test("failures keep their message and cost", async () => {
  const failure = Object.assign(new UserError("Limit reached"), { cost: 1.2 });
  const { manager } = setup({ fix: async () => { throw failure; } });
  manager.start("me/app", 1, "");
  const run = await finish(manager);
  assert.deepEqual([run.status, run.message, run.cost], ["failed", "Limit reached", 1.7]);
});

test("no changes, closed issues and used-up budgets all fail", async () => {
  const closed = async () => ({ ...(await setupIssue()), open: false });
  for (const change of [{ readDiff: async () => "" }, { getIssue: closed }, { verify: async () => ({ clear: true, reason: "", plan: "p", cost: 2 }) }] as Partial<Helpers>[]) {
    const { manager } = setup(change);
    manager.start("me/app", 1, "");
    assert.equal((await finish(manager)).status, "failed");
  }
});
const setupIssue = async () => ({ id: "", repo: "", number: 1, title: "", body: "", open: true, author: "", labels: [], createdAt: "", url: "" });

test("a run that was cut off by a restart is marked failed", async () => {
  const { manager, file } = setup({ verify: () => new Promise(() => {}) });
  manager.start("me/app", 1, "");
  await sleep(10);
  const run = setup({}, file).manager.list()[0];
  assert.deepEqual([run.status, run.message], ["failed", "IssuePilot was closed during this run."]);
});

test("a damaged history file does not stop the app", () => {
  const file = newFile();
  writeFileSync(file, "{broken");
  assert.deepEqual(setup({}, file).manager.list(), []);
});

test("failed checks go back to the agent, and a pass opens the pull request", async () => {
  const results = [{ passed: false, output: "total was 3" }, { passed: true, output: "ok" }];
  const plans: string[] = [];
  const { manager } = setup({ runChecks: async () => results.shift()!, fix: async (_t, plan) => { plans.push(plan); return { fixed: true, summary: "Done", cost: 0.1 }; } });
  manager.start("me/app", 1, "");
  const run = await finish(manager);
  assert.deepEqual([run.status, run.checks, plans.length], ["review", "passed", 2]);
  assert.match(plans[1], /total was 3/);
});

test("checks that keep failing never open a pull request by themselves", async () => {
  let fixes = 0;
  let submits = 0;
  const { manager, removed } = setup({
    runChecks: async () => ({ passed: false, output: "broken" }),
    fix: async () => { fixes++; return { fixed: true, summary: "Done", cost: 0.1 }; },
    submit: async () => { submits++; return { number: 7, url: "u", sha: "abc" }; },
  });
  const { id } = manager.start("me/app", 1, "");
  const run = await finish(manager);
  assert.deepEqual([run.status, run.checks, fixes, submits], ["fixed", "failed", 3, 0]);
  await manager.submit(id); // you decide
  assert.deepEqual([run.status, submits], ["review", 1]);
  assert.equal(removed.length, 1);
});

test("changes survive a pull request that could not be opened, and can be discarded", async () => {
  const { manager, removed } = setup({ submit: async () => { throw new UserError("No permission"); } });
  const { id } = manager.start("me/app", 1, "");
  const run = await finish(manager);
  assert.deepEqual([run.status, run.diff, removed.length], ["fixed", "+new line", 0]);
  assert.match(run.log.at(-1)!, /No permission/);
  await assert.rejects(manager.submit(id), /No permission/);
  await manager.discard(id);
  assert.deepEqual([run.status, removed.length], ["discarded", 1]);
});

test("merge happens once, uses the reviewed version, and closes the issue", async () => {
  const merged: unknown[] = [];
  const closed: unknown[] = [];
  const { manager } = setup({ mergePullRequest: async (...args) => { merged.push(args); await sleep(10); }, closeIssue: async (...args) => closed.push(args) });
  const { id } = manager.start("me/app", 1, "");
  const run = await finish(manager);
  const first = manager.merge(id);
  await assert.rejects(manager.merge(id), UserError);
  await first;
  assert.deepEqual([run.status, merged, closed], ["merged", [["me/app", 7, "abc"]], [["me/app", 1]]]);
});

test("sync notices a pull request that was merged or closed on GitHub", async () => {
  for (const [state, status] of [["merged", "merged"], ["closed", "discarded"], ["open", "review"]] as const) {
    const { manager } = setup({ getPullRequest: async () => state });
    const { id } = manager.start("me/app", 1, "");
    const run = await finish(manager);
    await manager.sync(id);
    assert.equal(run.status, status);
  }
});
