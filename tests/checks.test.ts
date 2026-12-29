import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { test } from "node:test";
import { runCommand } from "../lib/agent/checks.ts";
import { readDiff, undoCheckChanges } from "../lib/agent/workspace.ts";

const folder = () => mkdtempSync(path.join(tmpdir(), "checks-"));
const { signal } = new AbortController();

test("reports pass, fail and output, and hides our secrets", async () => {
  process.env.ANTHROPIC_API_KEY = "top-secret";
  process.env.CLAUDE_CODE_OAUTH_TOKEN = "top-secret-token";
  assert.deepEqual(await runCommand("node -e \"console.log(process.env.ANTHROPIC_API_KEY, process.env.CLAUDE_CODE_OAUTH_TOKEN)\"", folder(), signal), { passed: true, output: "undefined undefined" });
  const failed = await runCommand("echo first && node -e \"console.error('bad');process.exit(2)\"", folder(), signal);
  assert.equal(failed.passed, false);
  assert.match(failed.output, /first[\s\S]*bad/);
});

test("ends commands that take too long or are stopped", async () => {
  const slow = "node -e \"setTimeout(()=>{},60000)\"";
  const result = await runCommand(slow, folder(), signal, 700);
  assert.equal(result.passed, false);
  assert.match(result.output, /too long/);
  const controller = new AbortController();
  setTimeout(() => controller.abort(), 700);
  await assert.rejects(runCommand(slow, folder(), controller.signal));
});

test("files made or changed by the checks are not sent to GitHub", async () => {
  const dir = folder();
  const git = (...args: string[]) => execFileSync("git", args, { cwd: dir, stdio: "pipe" }).toString();
  git("init", "-q", "--template=");
  git("config", "core.autocrlf", "false");
  writeFileSync(path.join(dir, "a.js"), "old\n");
  git("add", ".");
  git("-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x", "--no-gpg-sign");
  writeFileSync(path.join(dir, "a.js"), "agent\n");
  await readDiff(dir);
  // Now the checks run and leave things behind.
  writeFileSync(path.join(dir, "a.js"), "changed by checks\n");
  mkdirSync(path.join(dir, "node_modules"));
  writeFileSync(path.join(dir, "node_modules", "x.js"), "");
  writeFileSync(path.join(dir, "odd [name].log"), "");
  await undoCheckChanges(dir);
  const diff = await readDiff(dir);
  assert.match(diff, /\+agent/);
  assert.doesNotMatch(diff, /node_modules|odd|changed by checks/);
  assert.equal(readFileSync(path.join(dir, "a.js"), "utf8"), "agent\n");
  assert.ok(existsSync(path.join(dir, "node_modules", "x.js")));
});
