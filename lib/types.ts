// The shapes of our data. The Go server sends exactly these, and TypeScript checks every component against them.

export type RunStatus = "queued" | "running" | "stuck" | "fixed" | "review" | "merged" | "stopped" | "failed" | "discarded";

/** One attempt by the agent to fix an issue. */
export type Run = {
  id: string;
  issueId: string; // "owner/repo#number"
  repo: string;
  number: number;
  title: string;
  status: RunStatus;
  auto: boolean; // started by itself when the issue was raised
  step: number; // position in STEPS (lib/run-steps.ts)
  position: number; // place in the queue, from 1; 0 when not waiting
  stopping: boolean; // you pressed Stop, and the worker has not reacted yet
  createdAt: string;
  startedAt: string | null;
  log: string[]; // what the agent did, oldest first
  message: string; // why it stopped, or what it changed
  plan: string;
  diff: string; // the code changes, as git prints them
  cost: number; // US dollars
  checks?: "passed" | "failed"; // missing when no checks ran
  checkOutput?: string;
  pr?: { number: number; url: string; sha: string }; // sha is the exact version you reviewed
};

export type Repo = {
  name: string; // "owner/repo"
  private: boolean;
  archived: boolean; // archived repos are read-only on GitHub
  hasMore: boolean; // true when the repo has more issues than we loaded
};

/** How the agent behaves in one repository. */
export type RepoRules = {
  name: string;
  private: boolean;
  archived: boolean;
  auto: boolean;
  who: "team" | "label"; // whose issues start by themselves
  maxPerDay: number;
  checkCommand: string;
};

export type Issue = {
  id: string; // "owner/repo#number", unique across all repos
  repo: string;
  number: number;
  title: string;
  body: string;
  open: boolean;
  author: string;
  trusted: boolean; // written by the owner, a member or a collaborator
  labels: string[];
  createdAt: string;
  url: string;
};

export type NewIssue = { repo: string; title: string; body: string };

export type EmailChoices = { email: string; emailReady: boolean; emailStuck: boolean; emailLimit: boolean };
export type Me = EmailChoices & {
  username: string;
  role: "admin" | "member";
  monthlyLimit: number;
  sampleGitHub: boolean;
  pretendAgent: boolean;
  mailReady: boolean;
};

export type Alert = { id: number; kind: "ready" | "stuck" | "done" | "limit"; title: string; body: string; issueId: string; read: boolean; createdAt: string };

export type Day = { date: string; opened: number; needed: number; cost: number };
export type RepoStat = { repo: string; opened: number; needed: number; cost: number };
export type Dashboard = { days: Day[]; repos: RepoStat[]; typicalMinutes: number | null; spent: number; monthlyLimit: number; places: number; busy: number };

export type Person = { username: string; role: "admin" | "member"; disabled: boolean; spent: number; monthlyLimit: number };
export type Invite = { id: number; name: string; reset: boolean; expiresAt: string };
export type Settings = { auto: boolean; runLimit: number; monthLimit: number };
