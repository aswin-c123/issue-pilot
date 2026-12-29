import type { Alert, Dashboard, Day, Invite, Issue, Me, Person, RepoRules, Run, RunStatus, Settings } from "./types";

// The public demo: a tiny pretend server inside your browser. Everything here is made up. No GitHub, no Claude, no real server.

const PLACES = 3; // runs that work at the same time
const PACE = 5; // seconds for each step of the pretend agent
const [SHOP, WEATHER, SCHOOL] = ["demo/shop-website", "demo/weather-app", "demo/school-portal"];
const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
const refuse = (message: string): never => { throw new Error(message); };

let me: Me = { username: "demo", role: "admin", monthlyLimit: 60, email: "", emailReady: true, emailStuck: true, emailLimit: true, sampleGitHub: true, pretendAgent: true, mailReady: false };
let settings: Settings = { auto: true, runLimit: 2, monthLimit: 100 };
const rules = (name: string, auto: boolean, isPrivate = false): RepoRules => ({ name, private: isPrivate, archived: false, auto, who: "team", maxPerDay: 10, checkCommand: "" });
let repos = [rules(SHOP, true), rules(WEATHER, true), rules(SCHOOL, false, true)];

const issue = (repo: string, number: number, minutes: number, author: string, title: string, body: string, trusted = true): Issue =>
  ({ id: `${repo}#${number}`, repo, number, title, body, open: true, author, trusted, labels: [], createdAt: ago(minutes), url: "https://github.com" });
const issues: Issue[] = [
  issue(SHOP, 31, 4, "meera", "Login button does nothing on mobile", "On my phone, tapping Login does nothing. It works on a laptop.\n\nExpected: the login page opens."),
  issue(WEATHER, 19, 9, "rahul", "Search box keeps the old city name", "After searching, the box still shows the previous city."),
  issue(SHOP, 30, 11, "meera", "Footer overlaps the text on small screens", "The last line of every page is hidden behind the footer."),
  issue(SHOP, 29, 14, "meera", "Checkout accepts an empty address", "I could place an order with no address.\n\nExpected: a message asking for it."),
  issue(SHOP, 28, 65, "rahul", "Cart total ignores the discount code", "The cart says \"Discount applied\", but the total stays the same.\n\nExpected: 10% off the total."),
  issue(SHOP, 25, 130, "visitor-user", "Make the site better", "", false),
  issue(SCHOOL, 8, 1500, "rahul", "Marks page is empty for new students", "New students see a blank page instead of \"No marks yet\"."),
  issue(SHOP, 24, 1600, "outside-user", "Add a dark theme", "Please add a dark theme.", false),
  { ...issue(WEATHER, 17, 1700, "meera", "Temperature shows NaN when the city is not found", "Search for \"asdf\" and the page shows NaN."), open: false },
];

const DIFF = `diff --git a/src/cart/total.js b/src/cart/total.js
@@ -1,3 +1,3 @@
 export function total(items, discount) {
-  return sum(items);
+  return sum(items) * (1 - discount);
 }`;

type DemoRun = Run & { began: number; detail: string };
let runs: DemoRun[] = [];
let alerts: Alert[] = [];
let nextId = 1;
let nextIssue = 40;

function addRun(i: Issue, auto: boolean, status: RunStatus, part: Partial<DemoRun> = {}) {
  const run: DemoRun = {
    id: String(nextId++), issueId: i.id, repo: i.repo, number: i.number, title: i.title, status, auto, step: 0, position: 0, stopping: false,
    createdAt: new Date().toISOString(), startedAt: null, log: [], message: "", plan: "", diff: "", cost: 0, began: 0, detail: "", ...part,
  };
  runs = [run, ...runs];
  return run;
}
const alert = (kind: Alert["kind"], title: string, run: { title: string; issueId: string }, createdAt = new Date().toISOString(), read = false) => {
  alerts = [{ id: nextId++, kind, title, body: run.title, issueId: run.issueId, read, createdAt }, ...alerts];
};
const ready = (run: DemoRun) => Object.assign(run, {
  status: "review", step: 5, cost: 0.42, checks: "passed", diff: DIFF, message: "The total now includes the discount.",
  log: ["Downloaded the latest code", "Read src/cart/total.js", "Verified the issue and made a plan", "Edited src/cart/total.js", "Ran the checks: all passed", `Opened pull request #${run.number + 100}`],
  pr: { number: run.number + 100, url: "https://github.com", sha: "demo" },
} satisfies Partial<Run>);

const by = (number: number) => issues.find((i) => i.number === number)!;
const fixed = ready(addRun(by(17), true, "review", { createdAt: ago(1690) }));
Object.assign(fixed, { status: "merged", step: 6, cost: 0.27 });
alert("done", "Issue fixed and closed", fixed, ago(1600), true);
const vague = addRun(by(25), false, "stuck", { step: 1, cost: 0.08, createdAt: ago(120), message: "The issue does not say what is wrong. Which page is it, and what should happen instead?", log: ["Downloaded the latest code"] });
alert("stuck", "The agent needs more detail", vague, ago(118));
alert("ready", "Pull request ready for you to merge", ready(addRun(by(28), true, "review", { createdAt: ago(60) })), ago(52));
addRun(by(30), false, "running", { createdAt: ago(3), began: Date.now() - 11_000 });
addRun(by(19), true, "running", { createdAt: ago(2), began: Date.now() - 6_000 });
addRun(by(31), true, "running", { createdAt: ago(1), began: Date.now() });
addRun(by(29), true, "queued");

/** Moves the pretend agents forward, based on how much time has passed. */
function advance() {
  for (const run of runs.filter((r) => r.status === "running")) {
    const step = Math.floor((Date.now() - run.began) / 1000 / PACE);
    const vagueIssue = !by(run.number).body.trim() && !run.detail;
    if (vagueIssue && step >= 2) {
      Object.assign(run, { status: "stuck", step: 1, cost: 0.08, message: vague.message });
      alert("stuck", "The agent needs more detail", run);
    } else if (step >= 5) {
      alert("ready", "Pull request ready for you to merge", ready(run));
    } else {
      Object.assign(run, { step, cost: 0.02 + step * 0.09, log: ["Downloaded the latest code", "Read src/cart/total.js", "Edited src/cart/total.js", "Ran the checks: all passed"].slice(0, step) });
    }
  }
  const waiting = () => runs.filter((r) => r.status === "queued").reverse();
  while (runs.filter((r) => r.status === "running").length < PLACES && waiting().length)
    Object.assign(waiting()[0], { status: "running", position: 0, began: Date.now(), startedAt: new Date().toISOString() });
  waiting().forEach((run, i) => { run.position = i + 1; });
}

// 90 made-up days. The same every time, so the charts do not jump.
const past = Array.from({ length: 90 }, (_, back) => {
  const wave = Math.sin(back * 1.7) + Math.sin(back * 0.6 + 1);
  const weekend = [0, 6].includes(new Date(Date.now() - back * 86_400_000).getUTCDay());
  const opened = back === 0 ? 2 : Math.max(0, Math.round((weekend ? 1 : 4.5) + wave * 1.4 - back / 45));
  const needed = opened > 2 && back % 3 === 0 ? 1 + (back % 2) : back % 11 === 5 ? 1 : 0;
  return { opened, needed, cost: opened * 0.36 + needed * 0.09 };
});

function dashboard(length: number): Dashboard {
  const days: Day[] = past.slice(0, length).map((d, back) => ({ ...d, date: new Date(Date.now() - back * 86_400_000).toISOString().slice(0, 10) })).reverse();
  const today = runs.filter((r) => Date.now() - Date.parse(r.createdAt) < 12 * 3600_000);
  const last = days[days.length - 1];
  last.opened += today.filter((r) => r.pr).length;
  last.needed += today.filter((r) => r.status === "stuck").length;
  last.cost += today.reduce((sum, r) => sum + r.cost, 0);
  const month = last.date.slice(0, 7);
  const all = length === 90 ? days : dashboard(90).days;
  const opened = days.reduce((sum, d) => sum + d.opened, 0), needed = days.reduce((sum, d) => sum + d.needed, 0);
  const part = (n: number, share: number) => Math.round(n * share);
  const stat = (repo: string, a: number, b: number) => ({ repo, opened: a, needed: b, cost: a * 0.36 + b * 0.09 });
  const shop = [part(opened, 0.55), part(needed, 0.5)], weather = [part(opened, 0.3), part(needed, 0.2)];
  return {
    days, typicalMinutes: 6, monthlyLimit: me.monthlyLimit, places: PLACES, busy: runs.filter((r) => r.status === "running").length,
    spent: all.filter((d) => d.date.startsWith(month)).reduce((sum, d) => sum + d.cost, 0),
    repos: [stat(SHOP, shop[0], shop[1]), stat(WEATHER, weather[0], weather[1]), stat(SCHOOL, opened - shop[0] - weather[0], needed - shop[1] - weather[1])],
  };
}

let people: Person[] = [
  { username: "demo", role: "admin", disabled: false, spent: 0, monthlyLimit: 60 },
  { username: "meera", role: "member", disabled: false, spent: 6.85, monthlyLimit: 15 },
  { username: "rahul", role: "member", disabled: false, spent: 12.1, monthlyLimit: 15 },
];
let invites: Invite[] = [{ id: 900, name: "New team member", reset: false, expiresAt: ago(-6 * 1440) }];

/** Answers like the Go server does. */
export function answer(method: string, path: string, body?: unknown): unknown {
  advance();
  return structuredClone(route(`${method} ${path.split("?")[0]}`, path, body)) ?? { ok: true };
}

// eslint-disable-next-line @typescript-eslint/no-explicit-any
function route(name: string, path: string, body: any): unknown {
  switch (name) {
    case "GET /api/me": return me;
    case "PATCH /api/me": return (me = { ...me, ...body });
    case "GET /api/issues": return { repos: repos.map((r) => ({ name: r.name, private: r.private, archived: false, hasMore: false })), issues };
    case "POST /api/issues": {
      const created = issue(body.repo, nextIssue++, 0, "demo", body.title, body.body);
      issues.unshift(created);
      const repo = repos.find((r) => r.name === body.repo)!;
      if (settings.auto && repo.auto && repo.who === "team") addRun(created, true, "queued");
      return created;
    }
    case "PATCH /api/issues": return Object.assign(by(body.number), { open: body.open });
    case "GET /api/runs": return { runs };
    case "POST /api/runs": {
      const run = addRun(by(body.number), false, "queued", { detail: body.detail.trim() });
      advance();
      return run;
    }
    case "PATCH /api/runs": {
      const run = runs.find((r) => r.id === body.id) ?? refuse("That run was not found.");
      if (body.action === "stop") Object.assign(run, { status: "stopped", position: 0, message: "You stopped this run." });
      if (body.action === "merge") {
        Object.assign(run, { status: "merged", step: 6, log: [...run.log, "You merged the pull request"] });
        by(run.number).open = false;
        alert("done", "Issue fixed and closed", run);
      }
      return;
    }
    case "GET /api/repos": return { repos, autoAllowed: settings.auto };
    case "PATCH /api/repos": repos = repos.map((r) => (r.name === body.name ? body : r)); return body;
    case "GET /api/dashboard": return dashboard(Number(new URLSearchParams(path.split("?")[1]).get("days")));
    case "GET /api/alerts": return { alerts };
    case "POST /api/alerts/read": alerts = alerts.map((a) => (!body.issueId || a.issueId === body.issueId ? { ...a, read: true } : a)); return;
    case "GET /api/people": people[0].spent = dashboard(90).spent; return { people, invites };
    case "PATCH /api/people":
      people = people.map((p) => (p.username === body.username ? body : p));
      if (body.username === me.username) me = { ...me, monthlyLimit: body.monthlyLimit };
      return;
    case "POST /api/people/reset": return { link: "https://example.com/join#made-up-demo-link" };
    case "POST /api/invites":
      invites = [{ id: nextId++, name: body.name, reset: false, expiresAt: ago(-7 * 1440) }, ...invites];
      return { link: "https://example.com/join#made-up-demo-link" };
    case "DELETE /api/invites": invites = invites.filter((v) => v.id !== body.id); return;
    case "GET /api/settings": return settings;
    case "PATCH /api/settings": return (settings = body);
  }
  return refuse("This part is turned off in the demo.");
}
