import type { Issue, NewIssue, Repo, Run } from "./types";

// How the browser talks to our own server. It never talks to GitHub or Claude directly.

async function call<T>(url: string, method: "GET" | "POST" | "PATCH" = "GET", body?: unknown): Promise<T> {
  let res: Response;
  try {
    res = await fetch(url, {
      method,
      cache: "no-store",
      headers: body ? { "content-type": "application/json" } : undefined,
      body: body ? JSON.stringify(body) : undefined,
    });
  } catch {
    throw new Error("IssuePilot is not running. In a terminal, run: npm run dev");
  }
  const data = await res.json().catch(() => null);
  if (!res.ok || !data) throw new Error(data?.error ?? "Something went wrong. Try again.");
  return data;
}

export const fetchIssues = () => call<{ repos: Repo[]; issues: Issue[] }>("/api/issues");
export const createIssue = (issue: NewIssue) => call<Issue>("/api/issues", "POST", issue);
export const setIssueOpen = ({ repo, number }: Issue, open: boolean) => call<Issue>("/api/issues", "PATCH", { repo, number, open });

export const fetchRuns = () => call<{ runs: Run[]; hasKey: boolean }>("/api/runs");
export const startRun = ({ repo, number }: Issue, detail: string) => call<Run>("/api/runs", "POST", { repo, number, detail });
export type RunAction = "stop" | "discard" | "submit" | "merge" | "sync";
export const changeRun = (id: string, action: RunAction) => call("/api/runs", "PATCH", { id, action });

type Settings = { checks: Record<string, string> };
export const fetchSettings = () => call<Settings>("/api/settings");
export const saveCheckCommand = (repo: string, command: string) => call<Settings>("/api/settings", "PATCH", { repo, command });

export const errorMessage = (e: unknown) => (e instanceof Error ? e.message : "Something went wrong. Try again.");
