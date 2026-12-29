// The shapes of our data. TypeScript checks every component against these.

export type RunStatus = "running" | "stuck" | "fixed" | "review" | "merged" | "stopped" | "failed" | "discarded";

/** One attempt by the agent to fix an issue. */
export type Run = {
  id: string;
  issueId: string; // "owner/repo#number"
  repo: string;
  number: number;
  title: string;
  status: RunStatus;
  step: number; // position in STEPS (lib/run-steps.ts)
  startedAt: string;
  log: string[]; // what the agent did, oldest first
  message: string; // why it stopped, or what it changed
  plan: string;
  diff: string; // the code changes, as git prints them
  cost: number; // US dollars, estimated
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

export type Issue = {
  id: string; // "owner/repo#number", unique across all repos
  repo: string;
  number: number;
  title: string;
  body: string;
  open: boolean;
  author: string;
  labels: string[];
  createdAt: string;
  url: string;
};

export type NewIssue = { repo: string; title: string; body: string };
