import type { Alert, Dashboard, EmailChoices, Invite, Issue, Me, NewIssue, Person, Repo, RepoRules, Run, Settings } from "./types";

// How the browser talks to our Go server. It never talks to GitHub or Claude directly.

export const DEMO = process.env.NEXT_PUBLIC_DEMO === "1";
type Method = "GET" | "POST" | "PATCH" | "DELETE";

async function call<T>(method: Method, path: string, body?: unknown): Promise<T> {
  // The public demo answers from the browser and never calls a server.
  if (process.env.NEXT_PUBLIC_DEMO === "1") return (await import("./demo")).answer(method, path, body) as T;

  let res: Response;
  try {
    res = await fetch(path, {
      method,
      cache: "no-store",
      headers: body ? { "content-type": "application/json" } : undefined,
      body: body ? JSON.stringify(body) : undefined,
    });
  } catch {
    throw new Error("IssuePilot could not be reached. Check your connection, then try again.");
  }
  const data = await res.json().catch(() => null);
  if (res.status === 401 && path !== "/api/login") location.replace("/login"); // the session ended
  if (!res.ok || !data) throw new Error(data?.error ?? "Something went wrong. Try again.");
  return data;
}

export const login = (username: string, password: string) => call("POST", "/api/login", { username, password });
export const logout = (everywhere: boolean) => call("POST", everywhere ? "/api/logout-everywhere" : "/api/logout");
export const changePassword = (old: string, fresh: string) => call("POST", "/api/password", { old, new: fresh });
export const checkInvite = (token: string) => call<{ name: string; reset: boolean }>("POST", "/api/invite/check", { token });
export const acceptInvite = (token: string, username: string, password: string) => call("POST", "/api/invite/use", { token, username, password });
export const fetchMe = () => call<Me>("GET", "/api/me");
export const saveMe = (choices: EmailChoices) => call<Me>("PATCH", "/api/me", choices);

export const fetchIssues = () => call<{ repos: Repo[]; issues: Issue[] }>("GET", "/api/issues");
export const createIssue = (issue: NewIssue) => call<Issue>("POST", "/api/issues", issue);
export const setIssueOpen = ({ repo, number }: Issue, open: boolean) => call<Issue>("PATCH", "/api/issues", { repo, number, open });

export type RunAction = "stop" | "discard" | "submit" | "merge" | "sync";
export const fetchRuns = () => call<{ runs: Run[] }>("GET", "/api/runs");
export const startRun = ({ repo, number }: Issue, detail: string) => call<Run>("POST", "/api/runs", { repo, number, detail });
export const changeRun = (id: string, action: RunAction) => call("PATCH", "/api/runs", { id, action });

export const fetchRepos = () => call<{ repos: RepoRules[]; autoAllowed: boolean }>("GET", "/api/repos");
export const saveRepo = (repo: RepoRules) => call<RepoRules>("PATCH", "/api/repos", repo);

export const fetchDashboard = (days: number, zone: string) => call<Dashboard>("GET", `/api/dashboard?days=${days}&zone=${encodeURIComponent(zone)}`);
export const fetchAlerts = () => call<{ alerts: Alert[] }>("GET", "/api/alerts");
/** Marks the alerts of one issue as read, or all alerts when no issue is given. */
export const readAlerts = (issueId = "") => call("POST", "/api/alerts/read", { issueId });

export const fetchPeople = () => call<{ people: Person[]; invites: Invite[] }>("GET", "/api/people");
export const savePerson = (person: Person) => call("PATCH", "/api/people", person);
export const resetPerson = (username: string) => call<{ link: string }>("POST", "/api/people/reset", { username });
export const invite = (name: string, monthlyLimit: number) => call<{ link: string }>("POST", "/api/invites", { name, monthlyLimit });
export const deleteInvite = (id: number) => call("DELETE", "/api/invites", { id });
export const fetchSettings = () => call<Settings>("GET", "/api/settings");
export const saveSettings = (settings: Settings) => call<Settings>("PATCH", "/api/settings", settings);

export const errorMessage = (e: unknown) => (e instanceof Error ? e.message : "Something went wrong. Try again.");
