// Runs after every build. On Windows, Next.js writes some page files into folders ("__next.a/b/__PAGE__.txt"),
// but the browser asks for "__next.a.b.__PAGE__.txt". This gives them the right names. On Linux there is nothing to do.
import { readdirSync, renameSync, rmSync } from "node:fs";
import path from "node:path";

function files(folder) {
  return readdirSync(folder, { withFileTypes: true }).flatMap((f) => (f.isDirectory() ? files(path.join(folder, f.name)) : [path.join(folder, f.name)]));
}
function fix(folder) {
  for (const entry of readdirSync(folder, { withFileTypes: true })) {
    if (!entry.isDirectory()) continue;
    const inside = path.join(folder, entry.name);
    if (!entry.name.startsWith("__next.")) { fix(inside); continue; }
    for (const file of files(inside)) renameSync(file, path.join(folder, path.relative(folder, file).split(path.sep).join(".")));
    rmSync(inside, { recursive: true });
  }
}
fix("out");
