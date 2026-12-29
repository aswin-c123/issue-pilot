import assert from "node:assert/strict";
import { mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import type { AddressInfo } from "node:net";
import { tmpdir } from "node:os";
import path from "node:path";
import { after, before, beforeEach, test } from "node:test";

// Runs the real Agent SDK against a pretend Claude server, so it is free.
// Each test lists the tool calls that "Claude" makes, in order.

type Call = { name: string; input: object };
type Request = { model: string; tools?: { name: string }[]; messages: { role: string; content: string | { type: string; content?: unknown; is_error?: boolean }[] }[] };
let script: Call[] = [];
let requests: Request[] = [];
let keys: (string | undefined)[] = [];
let bearers: (string | undefined)[] = [];
let outputTokens = 10;
let hang = false;

const server = createServer(async (req, res) => {
  let text = "";
  for await (const part of req) text += part;
  if (!req.url?.startsWith("/v1/messages") || req.url.includes("count_tokens")) return void res.writeHead(404, { "content-type": "application/json" }).end("{}");
  const body = JSON.parse(text) as Request;
  requests.push(body);
  keys.push(req.headers["x-api-key"] as string);
  bearers.push(req.headers.authorization);
  if (hang) return;
  const call = script[body.messages.filter((m) => m.role === "assistant").length] ?? script.at(-1)!;
  res.writeHead(200, { "content-type": "text/event-stream" });
  const send = (type: string, data: object) => res.write(`event: ${type}\ndata: ${JSON.stringify({ type, ...data })}\n\n`);
  send("message_start", { message: { id: `msg_${requests.length}`, type: "message", role: "assistant", model: body.model, content: [], stop_reason: null, stop_sequence: null, usage: { input_tokens: 10, output_tokens: 1 } } });
  send("content_block_start", { index: 0, content_block: { type: "tool_use", id: `toolu_${requests.length}`, name: call.name, input: {} } });
  send("content_block_delta", { index: 0, delta: { type: "input_json_delta", partial_json: JSON.stringify(call.input) } });
  send("content_block_stop", { index: 0 });
  send("message_delta", { delta: { stop_reason: "tool_use", stop_sequence: null }, usage: { output_tokens: outputTokens } });
  send("message_stop", {});
  res.end();
});

const base = mkdtempSync(path.join(tmpdir(), "agent-"));
process.env.LOCALAPPDATA = path.join(base, "data"); // keep test files away from the real ones
process.env.ANTHROPIC_API_KEY = "test-key";
delete process.env.CLAUDE_CODE_OAUTH_TOKEN; // never use a real login in a test
process.env.GH_TOKEN = "github-secret";
let agent: typeof import("../lib/agent/agent.ts");
const task = { title: "Wrong total", body: "The total is wrong.", detail: "" };
const answer = (input: object) => ({ name: "StructuredOutput", input });
const CLEAR = answer({ clear: true, reason: "Real bug", plan: "Change a.js" });

before(async () => {
  await new Promise<void>((done) => server.listen(0, "127.0.0.1", done));
  process.env.ANTHROPIC_BASE_URL = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  agent = await import("../lib/agent/agent.ts");
});
after(() => { server.closeAllConnections(); server.close(); });
beforeEach(() => { requests = []; keys = []; bearers = []; outputTokens = 10; hang = false; });

function limits(name: string, budget = 1) {
  const folder = path.join(base, name);
  writeFileSync(path.join(base, "secret.txt"), "TOP-SECRET");
  const log: string[] = [];
  const controller = new AbortController();
  return { folder, log, controller, value: { folder, budget, signal: controller.signal, log: (line: string) => void log.push(line) } };
}
async function repo(name: string) {
  const { mkdirSync } = await import("node:fs");
  mkdirSync(path.join(base, name));
  writeFileSync(path.join(base, name, "a.js"), "const total = 1;\n");
  return limits(name);
}

test("verify returns the answer, with only the read tools", async () => {
  const { folder, log, value } = await repo("one");
  script = [{ name: "Read", input: { file_path: path.join(folder, "a.js") } }, CLEAR];
  const result = await agent.verify(task, value);
  assert.equal(result.clear, true);
  assert.equal(result.plan, "Change a.js");
  assert.deepEqual(log, ["Read a.js", "Wrote its conclusion"]);
  const main = requests.filter((r) => r.tools?.length);
  // DeferredToolPlaceholder is added by the SDK itself. The guard refuses it, like any tool we did not list.
  const names = new Set(main.flatMap((r) => r.tools!.map((t) => t.name)).filter((n) => n !== "DeferredToolPlaceholder"));
  assert.deepEqual([...names].sort(), ["Glob", "Grep", "Read", "StructuredOutput"]);
  assert.ok(main.every((r) => r.model === "claude-opus-5-6"));
  assert.deepEqual([...new Set(keys)], ["test-key"]);
  assert.ok(!JSON.stringify(requests).includes("github-secret"));
});

test("a file outside the repo is blocked and never reaches Claude", async () => {
  const { log, value } = await repo("two");
  script = [{ name: "Read", input: { file_path: path.join(base, "secret.txt") } }, { name: "Write", input: { file_path: "a.js", content: "x" } }, CLEAR];
  await agent.verify(task, value);
  assert.ok(log.some((l) => l.startsWith("Blocked")), log.join());
  assert.ok(!JSON.stringify(requests).includes("TOP-SECRET"));
  assert.equal(readFileSync(path.join(base, "two", "a.js"), "utf8"), "const total = 1;\n");
});

test("fix can edit files", async () => {
  const { folder, value } = await repo("three");
  const file_path = path.join(folder, "a.js");
  script = [{ name: "Read", input: { file_path } }, { name: "Edit", input: { file_path, old_string: "1", new_string: "2" } }, answer({ fixed: true, summary: "Changed it" })];
  const result = await agent.fix(task, "plan", value);
  assert.equal(result.fixed, true);
  assert.equal(readFileSync(file_path, "utf8"), "const total = 2;\n");
});

test("the spending limit stops the agent", async () => {
  const { folder, value } = await repo("four");
  outputTokens = 100_000; // pretend each reply is expensive
  script = [{ name: "Read", input: { file_path: path.join(folder, "a.js") } }];
  await assert.rejects(agent.verify(task, { ...value, budget: 0.5 }), (e: Error & { cost: number }) => /spending limit/.test(e.message) && e.cost > 0);
});

test("Stop ends a run that is waiting for Claude", async () => {
  const { controller, value } = await repo("five");
  hang = true;
  setTimeout(() => controller.abort(), 4000);
  const started = Date.now();
  await assert.rejects(agent.verify(task, value));
  assert.ok(Date.now() - started < 12_000);
});

test("a subscription token is used instead of the API key", async () => {
  const { value } = await repo("six");
  process.env.CLAUDE_CODE_OAUTH_TOKEN = "fake-subscription-token";
  try {
    script = [CLEAR];
    await agent.verify(task, value);
  } finally {
    delete process.env.CLAUDE_CODE_OAUTH_TOKEN;
  }
  assert.deepEqual([...new Set(bearers)], ["Bearer fake-subscription-token"]);
  assert.deepEqual([...new Set(keys)], [undefined]);
});
