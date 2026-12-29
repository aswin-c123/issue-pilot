import "server-only"; // the build fails if browser code ever imports this file
import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { UserError } from "./errors";
import type { Issue, NewIssue, Repo } from "./types";

const API = "https://api.github.com";
const ISSUES_PER_REPO = 100;
const run = promisify(execFile);
let cached: { token: string; at: number } | null = null;

/** Borrows the login of the GitHub CLI on this PC. The token never leaves the server. */
async function getToken() {
  if (cached && Date.now() - cached.at < 5 * 60_000) return cached.token;
  try {
    const { stdout } = await run("gh", ["auth", "token"], { windowsHide: true });
    cached = { token: stdout.trim(), at: Date.now() };
    return cached.token;
  } catch {
    throw new UserError("Not logged in to GitHub. In a terminal, run: gh auth login", 401);
  }
}

/** Sends one request to GitHub and turns failures into clear messages. */
async function github(path: string, method: "GET" | "POST" | "PATCH" | "PUT", body?: unknown) {
  const token = await getToken();
  let res: Response;
  try {
    res = await fetch(API + path, {
      method,
      cache: "no-store",
      signal: AbortSignal.timeout(20_000),
      headers: {
        authorization: `Bearer ${token}`,
        accept: "application/vnd.github+json",
        "user-agent": "issue-pilot",
        "x-github-api-version": "2022-11-28",
      },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new UserError("Could not reach GitHub. Check your internet connection.", 502);
  }
  if (res.ok) return res.json();
  if (res.status === 401) {
    cached = null;
    throw new UserError("Your GitHub login has expired. In a terminal, run: gh auth login", 401);
  }
  if (res.status === 429 || res.headers.get("x-ratelimit-remaining") === "0")
    throw new UserError("GitHub's request limit was reached. Try again in a few minutes.", 429);
  const detail = await res.json().then((d) => d?.message, () => undefined);
  throw new UserError(`GitHub refused the request: ${detail ?? res.status}`, res.status);
}

// GraphQL lets us ask for all repos and their issues together.
// Its issue lists never include pull requests; the REST issue lists do.
const OVERVIEW = `query($after: String, $count: Int!) {
  viewer {
    repositories(first: 25, after: $after, ownerAffiliations: OWNER, orderBy: {field: UPDATED_AT, direction: DESC}) {
      pageInfo { hasNextPage endCursor }
      nodes {
        nameWithOwner isPrivate isArchived hasIssuesEnabled
        issues(first: $count, orderBy: {field: CREATED_AT, direction: DESC}) {
          totalCount
          nodes { number title body state createdAt url author { login } labels(first: 10) { nodes { name } } }
        }
      }
    }
  }
}`;

type OverviewRepo = {
  nameWithOwner: string;
  isPrivate: boolean;
  isArchived: boolean;
  hasIssuesEnabled: boolean;
  issues: {
    totalCount: number;
    nodes: {
      number: number; title: string; body: string; state: string; createdAt: string; url: string;
      author: { login: string } | null;
      labels: { nodes: { name: string }[] } | null;
    }[];
  };
};

/** Every repo you own, with the newest issues of each. */
export async function getOverview(): Promise<{ repos: Repo[]; issues: Issue[] }> {
  const repos: Repo[] = [];
  const issues: Issue[] = [];
  let after: string | null = null;
  do {
    const json = await github("/graphql", "POST", { query: OVERVIEW, variables: { after, count: ISSUES_PER_REPO } });
    const page: { nodes: OverviewRepo[]; pageInfo: { hasNextPage: boolean; endCursor: string } } | undefined = json.data?.viewer?.repositories;
    if (!page) throw new UserError(json.errors?.[0]?.message ?? "GitHub sent an unexpected answer.", 502);
    for (const r of page.nodes) {
      if (!r.hasIssuesEnabled) continue;
      const repo = r.nameWithOwner;
      repos.push({ name: repo, private: r.isPrivate, archived: r.isArchived, hasMore: r.issues.totalCount > ISSUES_PER_REPO });
      for (const i of r.issues.nodes) {
        issues.push({
          id: `${repo}#${i.number}`, repo, number: i.number, title: i.title, body: i.body, open: i.state === "OPEN",
          author: i.author?.login ?? "deleted user", labels: i.labels?.nodes.map((l) => l.name) ?? [], createdAt: i.createdAt, url: i.url,
        });
      }
    }
    after = page.pageInfo.hasNextPage ? page.pageInfo.endCursor : null;
  } while (after);
  return { repos, issues };
}

type RestIssue = {
  number: number;
  title: string;
  body: string | null;
  state: string;
  user: { login: string } | null;
  labels: (string | { name?: string })[];
  created_at: string;
  html_url: string;
  pull_request?: unknown;
};

const fromRest = (repo: string, i: RestIssue): Issue => ({
  id: `${repo}#${i.number}`,
  repo,
  number: i.number,
  title: i.title,
  body: i.body ?? "",
  open: i.state === "open",
  author: i.user?.login ?? "deleted user",
  labels: i.labels.map((l) => (typeof l === "string" ? l : (l.name ?? ""))).filter(Boolean),
  createdAt: i.created_at,
  url: i.html_url,
});

/** One issue, fresh from GitHub. */
export async function getIssue(repo: string, number: number) {
  const issue: RestIssue = await github(`/repos/${repo}/issues/${number}`, "GET");
  if (issue.pull_request) throw new UserError("That is a pull request, not an issue.");
  return fromRest(repo, issue);
}

export async function createIssue({ repo, title, body }: NewIssue) {
  return fromRest(repo, await github(`/repos/${repo}/issues`, "POST", { title, body }));
}

export async function setIssueOpen(repo: string, number: number, open: boolean) {
  return fromRest(repo, await github(`/repos/${repo}/issues/${number}`, "PATCH", { state: open ? "open" : "closed" }));
}

export async function createPullRequest(repo: string, pr: { title: string; head: string; base: string; body: string }) {
  const { number, html_url } = await github(`/repos/${repo}/pulls`, "POST", pr);
  return { number: number as number, url: html_url as string };
}

export async function getPullRequest(repo: string, number: number): Promise<"open" | "merged" | "closed"> {
  const pr = await github(`/repos/${repo}/pulls/${number}`, "GET");
  return pr.merged ? "merged" : pr.state;
}

/** Merges only if the pull request still holds the version you reviewed. */
export async function mergePullRequest(repo: string, number: number, sha: string) {
  const allowed = await github(`/repos/${repo}`, "GET");
  const merge_method = allowed.allow_squash_merge ? "squash" : allowed.allow_merge_commit ? "merge" : "rebase";
  await github(`/repos/${repo}/pulls/${number}/merge`, "PUT", { merge_method, sha });
}
