import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { test } from "node:test";
import type { Run } from "../lib/types.ts";

// A local folder plays the part of GitHub.
test("push creates only a new branch, and a second try is safe", async () => {
  const base = mkdtempSync(path.join(tmpdir(), "push-"));
  process.env.LOCALAPPDATA = path.join(base, "data");
  const { commitAndPush, readDiff } = await import("../lib/agent/workspace.ts");
  const git = (cwd: string, ...args: string[]) => execFileSync("git", ["-c", "user.name=t", "-c", "user.email=t@t", ...args], { cwd, stdio: "pipe" }).toString().trim();

  const source = path.join(base, "source");
  const remote = path.join(base, "remote.git");
  mkdirSync(source);
  git(source, "init", "-q", "-b", "trunk");
  writeFileSync(path.join(source, "a.js"), "old\n");
  git(source, "add", ".");
  git(source, "commit", "-qm", "first", "--no-gpg-sign");
  git(base, "clone", "-q", "--bare", source, remote);
  const before = git(remote, "rev-parse", "trunk");

  const folder = path.join(base, "data", "IssuePilot", "repos", "me", "app", "issue-4");
  mkdirSync(folder, { recursive: true });
  git(folder, "clone", "-q", "--depth", "1", "--template=", `file://${remote.replaceAll("\\", "/")}`, ".");
  writeFileSync(path.join(folder, "a.js"), "new\n");
  await readDiff(folder);

  const run = { id: "12345678-aaaa", repo: "me/app", number: 4, title: "Odd \"title\" && $(x)" } as Run;
  const first = await commitAndPush(run);
  assert.deepEqual([first.branch, first.base], ["agent/issue-4-12345678", "trunk"]);
  assert.deepEqual(await commitAndPush(run), first);
  assert.equal(git(remote, "rev-parse", "trunk"), before);
  assert.equal(git(remote, "rev-parse", first.branch), first.sha);
  assert.equal(git(remote, "show", `${first.branch}:a.js`), "new");
  assert.equal(git(remote, "log", "-1", "--format=%s", first.branch), 'Fix #4: Odd "title" && $(x)');
});
