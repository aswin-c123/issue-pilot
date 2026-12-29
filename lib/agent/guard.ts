import { realpathSync } from "node:fs";
import path from "node:path";

// The security guard. Every tool call from the agent is checked here before it runs.
// The agent may only touch files inside its own copy of the repo.

const FILE_TOOLS = ["Read", "Edit", "Write"];
const SEARCH_TOOLS = ["Glob", "Grep"];

/** Returns why a tool call is refused, or null when it is allowed. */
export function refuse(root: string, tool: string, input: unknown): string | null {
  if (tool === "StructuredOutput") return null; // how the agent hands in its final answer
  const args = (input ?? {}) as Record<string, unknown>;

  if (FILE_TOOLS.includes(tool)) return refusePath(root, args.file_path);

  if (SEARCH_TOOLS.includes(tool)) {
    const filter = tool === "Glob" ? args.pattern : args.glob; // Grep's own pattern is text to find, not a path
    if (args.path !== undefined) {
      const reason = refusePath(root, args.path);
      if (reason) return reason;
    }
    return filter === undefined ? null : refusePattern(filter);
  }

  return `The tool ${tool} is not allowed.`;
}

function refusePath(root: string, value: unknown): string | null {
  if (typeof value !== "string" || !value || value.includes("\0") || value.startsWith("~")) return "That path is not valid.";
  const full = path.resolve(root, value);
  if (full.slice(path.parse(full).root.length).includes(":")) return "That path is not valid."; // hidden Windows streams: file.txt:secret

  // Compare real locations, so links and short names cannot hide where a path leads.
  const inside = path.relative(realpathSync.native(root), realLocation(full));
  if (inside === ".." || inside.startsWith(".." + path.sep) || path.isAbsolute(inside)) return "That path is outside the repository.";
  return hasGitFolder(inside) ? "The .git folder is off limits." : null;
}

function refusePattern(value: unknown): string | null {
  if (typeof value !== "string") return "That search pattern is not valid.";
  if (value.includes("..") || /(^|[{,!])\s*([~/\\]|[A-Za-z]:)/.test(value)) return "Search patterns must stay inside the repository.";
  return hasGitFolder(value) ? "The .git folder is off limits." : null;
}

// Windows ignores letter case and trailing dots or spaces, so ".GIT." is also ".git".
const hasGitFolder = (value: string) => value.split(/[\\/{},]/).some((part) => /^\.git[. ]*$/i.test(part));

/** The real location of a path. For a file that does not exist yet, uses its nearest existing folder. */
function realLocation(full: string): string {
  try {
    return realpathSync.native(full);
  } catch {
    const parent = path.dirname(full);
    return parent === full ? full : path.join(realLocation(parent), path.basename(full));
  }
}
