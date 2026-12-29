import type { Issue, NewIssue, Repo, Run } from "./types";

// The public demo. Everything here is made up and stays in your browser: no GitHub, no Claude, no server.

const NAMES = ["demo/shop-website", "demo/weather-app"];
const repos: Repo[] = NAMES.map((name) => ({ name, private: false, archived: false, hasMore: false }));

function make(repo: string, number: number, title: string, body: string, days: number): Issue {
  return {
    id: `${repo}#${number}`, repo, number, title, body, open: true, author: "demo-user", labels: ["bug"],
    createdAt: new Date(Date.now() - days * 86_400_000).toISOString(), url: "https://github.com",
  };
}

let issues: Issue[] = [
  make(NAMES[0], 14, "Cart total ignores the discount code", 'The cart says "Discount applied", but the total stays the same.\n\nExpected: 10% off the total.', 1),
  make(NAMES[0], 11, "Make the site better", "", 2),
  make(NAMES[1], 6, "Temperature shows NaN when the city is not found", "Searching for a city that does not exist shows NaN.\n\nExpected: a clear message.", 4),
];
let runs: (Run & { at: number; vague: boolean })[] = [];
let checks: Record<string, string> = {};
let nextNumber = 20;

const copy = <T>(value: T) => Promise.resolve(structuredClone(value));
const find = (repo: string, number: number) => issues.find((i) => i.repo === repo && i.number === number)!;
const change = (issue: Issue, part: Partial<Issue>) => {
  const next = { ...issue, ...part };
  issues = issues.map((i) => (i.id === next.id ? next : i));
  return next;
};

export const fetchIssues = () => copy({ repos, issues });

export function createIssue({ repo, title, body }: NewIssue) {
  const issue = { ...make(repo, nextNumber++, title, body, 0), labels: [] };
  issues = [issue, ...issues];
  return copy(issue);
}

export const setIssueOpen = ({ repo, number }: Issue, open: boolean) => copy(change(find(repo, number), { open }));

const DIFF = `diff --git a/src/example.js b/src/example.js
@@ -1,3 +1,3 @@
 export function total(items, discount) {
-  return sum(items);
+  return sum(items) * (1 - discount);
 }`;

/** Moves the pretend agent forward, based on how much time has passed. */
function advance(run: (typeof runs)[number]) {
  if (run.status !== "running") return;
  const seconds = (Date.now() - run.at) / 1000;
  if (seconds > 2) Object.assign(run, { step: 1, log: ["Downloaded the latest code"] });
  if (seconds > 4) {
    if (run.vague) return Object.assign(run, { status: "stuck", cost: 0.05, message: "The issue does not say what is wrong. Which page, and what should happen?" });
    Object.assign(run, { step: 2, log: ["Downloaded the latest code", "Read src/example.js", "Verified the issue and made a plan"] });
  }
  if (seconds > 7) {
    Object.assign(run, {
      status: "review", step: 5, cost: 0.31, checks: "passed", diff: DIFF, message: "The total now includes the discount.",
      log: [...run.log, "Edited src/example.js", "The checks passed", `Opened pull request #${run.number + 100}`],
      pr: { number: run.number + 100, url: "https://github.com", sha: "demo" },
    });
  }
}

export function fetchRuns() {
  runs.forEach(advance);
  return copy({ runs: runs as Run[], hasLogin: true });
}

export function startRun({ id, repo, number, title, body }: Issue, detail: string) {
  const run = {
    id: crypto.randomUUID(), issueId: id, repo, number, title, status: "running" as const, step: 0, startedAt: new Date().toISOString(),
    log: [], message: "", plan: "", diff: "", cost: 0, at: Date.now(), vague: !body.trim() && !detail.trim(),
  };
  runs = [run, ...runs];
  return copy(run as Run);
}

export function changeRun(id: string, action: "stop" | "discard" | "submit" | "merge" | "sync") {
  const run = runs.find((r) => r.id === id)!;
  if (action === "stop") Object.assign(run, { status: "stopped", message: "You stopped this run." });
  if (action === "discard") Object.assign(run, { status: "discarded", message: "You discarded these changes.", diff: "" });
  if (action === "merge") {
    Object.assign(run, { status: "merged", step: 6, log: [...run.log, "You merged the pull request"] });
    change(find(run.repo, run.number), { open: false });
  }
  return copy({ ok: true });
}

export const fetchSettings = () => copy({ checks });

export function saveCheckCommand(repo: string, command: string) {
  checks = { ...checks, [repo]: command.trim() };
  if (!command.trim()) delete checks[repo];
  return copy({ checks });
}
