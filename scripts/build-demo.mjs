// Builds the public demo: only the screens, with made-up data. No server code and no secrets go in.
import { spawnSync } from "node:child_process";
import { cpSync, rmSync, writeFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.dirname(path.dirname(fileURLToPath(import.meta.url)));
const demo = path.join(root, ".demo");
const SERVER_ONLY = ["app/api", "lib/agent", "lib/github.ts", "lib/http.ts"].map((p) => path.join(root, p));

rmSync(demo, { recursive: true, force: true });
for (const name of ["app", "components", "lib", "package.json", "tsconfig.json"])
  cpSync(path.join(root, name), path.join(demo, name), { recursive: true, filter: (from) => !SERVER_ONLY.includes(from) });

writeFileSync(path.join(demo, "next.config.ts"), `export default { output: "export", turbopack: { root: ${JSON.stringify(root)} } };\n`);

const { ANTHROPIC_API_KEY: _a, CLAUDE_CODE_OAUTH_TOKEN: _b, ...env } = process.env;
const next = path.join(root, "node_modules", "next", "dist", "bin", "next");
const result = spawnSync(process.execPath, [next, "build"], { cwd: demo, stdio: "inherit", env: { ...env, NEXT_PUBLIC_DEMO: "1" } });
process.exit(result.status ?? 1);
