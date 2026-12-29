import { spawn } from "node:child_process";
import { mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import path from "node:path";
import { DATA_DIR } from "./workspace.ts";

// Runs the check command that you typed for a repo in Settings, such as "npm install && npm test".

const FILE = path.join(DATA_DIR, "settings.json");
const TIME_LIMIT = 10 * 60_000;
const KEEP_OUTPUT = 8000;

export type CheckResult = { passed: boolean; output: string };

export function getCheckCommands(): Record<string, string> {
  try {
    return JSON.parse(readFileSync(FILE, "utf8")).checks ?? {};
  } catch {
    return {};
  }
}

export function setCheckCommand(repo: string, command: string) {
  const checks = getCheckCommands();
  if (command) checks[repo] = command;
  else delete checks[repo];
  mkdirSync(DATA_DIR, { recursive: true });
  writeFileSync(FILE + ".tmp", JSON.stringify({ checks }, null, 2));
  renameSync(FILE + ".tmp", FILE);
}

/** Returns null when the repo has no check command. */
export async function runChecks(repo: string, folder: string, signal: AbortSignal): Promise<CheckResult | null> {
  const command = getCheckCommands()[repo];
  return command ? runCommand(command, folder, signal) : null;
}

export function runCommand(command: string, folder: string, signal: AbortSignal, timeLimit = TIME_LIMIT): Promise<CheckResult> {
  signal.throwIfAborted();
  // The project's code has no use for our secrets.
  const { ANTHROPIC_API_KEY: _a, CLAUDE_CODE_OAUTH_TOKEN: _e, GH_TOKEN: _b, GITHUB_TOKEN: _c, NODE_ENV: _d, ...env } = process.env;

  return new Promise((resolve, reject) => {
    const child = spawn(command, { cwd: folder, shell: true, windowsHide: true, detached: process.platform !== "win32", stdio: ["ignore", "pipe", "pipe"], env: { ...env, CI: "true" } as unknown as NodeJS.ProcessEnv });
    let output = "";
    let timedOut = false;
    const add = (part: Buffer) => { output = (output + part.toString()).slice(-KEEP_OUTPUT); };
    child.stdout.on("data", add);
    child.stderr.on("data", add);

    const kill = () => killTree(child.pid);
    const timer = setTimeout(() => { timedOut = true; kill(); }, timeLimit);
    signal.addEventListener("abort", kill);
    const end = () => { clearTimeout(timer); signal.removeEventListener("abort", kill); };

    child.on("error", (e) => { end(); reject(e); });
    child.on("close", (code) => {
      end();
      if (signal.aborted) return reject(signal.reason);
      if (timedOut) output += "\nStopped: the checks took too long.";
      resolve({ passed: code === 0 && !timedOut, output: output.replace(/\x1b\[[0-9;]*[A-Za-z]/g, "").trim() }); // without color codes
    });
  });
}

/** Ends the command and everything it started. */
function killTree(pid?: number) {
  if (!pid) return;
  if (process.platform === "win32") spawn("taskkill", ["/pid", String(pid), "/T", "/F"], { windowsHide: true, stdio: "ignore" });
  else try { process.kill(-pid, "SIGKILL"); } catch {}
}
