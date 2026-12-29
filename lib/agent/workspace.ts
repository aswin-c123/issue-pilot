import { execFile } from "node:child_process";
import { appendFile, mkdir, rm } from "node:fs/promises";
import { homedir } from "node:os";
import path from "node:path";
import { promisify } from "node:util";
import { UserError } from "../errors.ts";
import type { Run } from "../types.ts";

// The workbench. Downloads a separate copy of the repo for each issue.

const run = promisify(execFile);
const MAX_DIFF = 200_000;

/** Kept away from the app folder, so the agent is never near the app's key file. */
export const DATA_DIR = path.join(process.env.LOCALAPPDATA ?? path.join(homedir(), ".local", "share"), "IssuePilot");

// Log in through the GitHub CLI for one command only. The token is never saved in the copy.
const LOGIN = ["-c", "credential.helper=", "-c", "credential.helper=!gh auth git-credential"];

const folderFor = (repo: string, number: number) => path.join(DATA_DIR, "repos", ...repo.split("/"), `issue-${number}`);

async function git(args: string[], cwd: string, signal?: AbortSignal) {
  const { ANTHROPIC_API_KEY: _a, CLAUDE_CODE_OAUTH_TOKEN: _b, ...env } = process.env; // git has no use for these secrets
  const { stdout } = await run("git", args, {
    cwd, signal, windowsHide: true, maxBuffer: 50_000_000,
    env: { ...env, GIT_TERMINAL_PROMPT: "0", GIT_LFS_SKIP_SMUDGE: "1" },
  });
  return stdout;
}

/** Downloads the newest code into a clean folder. */
export async function prepare(repo: string, number: number, signal: AbortSignal) {
  const folder = folderFor(repo, number);
  await removeCopy(repo, number);
  await mkdir(folder, { recursive: true });
  try {
    await git([
      ...LOGIN, "clone", "--depth", "1", "--no-tags", "--template=",
      "-c", "core.hooksPath=/dev/null", // never run scripts through git
      "-c", "core.symlinks=false", // links become plain text files, so they cannot point outside
      "-c", "core.autocrlf=false", "-c", "core.longpaths=true",
      `https://github.com/${repo}.git`, ".",
    ], folder, signal);
  } catch (e) {
    if (signal.aborted) throw e;
    console.error(e);
    throw new UserError("Could not download the code from GitHub. Check your internet connection and access to this repository.");
  }
  await git(["rev-parse", "HEAD"], folder, signal).catch(() => {
    throw new UserError("This repository has no code yet.");
  });
  return folder;
}

/** Everything the agent changed, including new files. */
export async function readDiff(folder: string, signal?: AbortSignal) {
  await git(["add", "-A"], folder, signal);
  const diff = await git(["diff", "--cached", "--no-color", "--no-ext-diff", "--no-textconv"], folder, signal);
  return diff.length > MAX_DIFF ? diff.slice(0, MAX_DIFF) + "\n(The rest is too long to show.)" : diff;
}

/** Removes what the checks changed, so only the agent's own work is sent to GitHub. Call after readDiff. */
export async function undoCheckChanges(folder: string, signal?: AbortSignal) {
  await git(["restore", "."], folder, signal); // back to the version that readDiff recorded
  const added = await git(["ls-files", "--others", "--exclude-standard", "--directory", "-z"], folder, signal);
  // Ignore new files such as node_modules. They stay, so the next check is faster.
  const lines = added.split("\0").filter(Boolean).map((name) => "/" + name.replace(/[\\*?[\] ]/g, "\\$&"));
  await mkdir(path.join(folder, ".git", "info"), { recursive: true });
  await appendFile(path.join(folder, ".git", "info", "exclude"), lines.join("\n") + "\n");
}

/** Saves the recorded changes on a new branch and sends that branch to GitHub. Never touches the main branch. */
export async function commitAndPush(run: Run, signal?: AbortSignal) {
  const folder = folderFor(run.repo, run.number);
  const branch = `agent/issue-${run.number}-${run.id.slice(0, 8)}`; // new for every run, so nothing is overwritten
  const base = (await git(["rev-parse", "--abbrev-ref", "origin/HEAD"], folder, signal)).trim().replace(/^origin\//, "");
  await git(["switch", "-C", branch], folder, signal);
  // Empty when an earlier try already saved them.
  if ((await git(["diff", "--cached", "--name-only"], folder, signal)).trim())
    await git(["commit", "--no-verify", "--no-gpg-sign", "-m", `Fix #${run.number}: ${run.title}`], folder, signal);
  await git([...LOGIN, "push", "--no-verify", "origin", `HEAD:refs/heads/${branch}`], folder, signal);
  return { branch, base, sha: (await git(["rev-parse", "HEAD"], folder)).trim() };
}

export async function removeCopy(repo: string, number: number) {
  await rm(folderFor(repo, number), { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
}
