import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { test } from "node:test";
import { refuse } from "../lib/agent/guard.ts";

const base = mkdtempSync(path.join(tmpdir(), "guard-"));
const root = path.join(base, "repo");
mkdirSync(path.join(root, "src"), { recursive: true });
mkdirSync(path.join(root, ".git"));
mkdirSync(path.join(base, "repo-secret"));
writeFileSync(path.join(root, "src", "a.js"), "");
writeFileSync(path.join(base, "repo-secret", "key.txt"), "");
symlinkSync(path.join(base, "repo-secret"), path.join(root, "link"), "junction");

const read = (file_path: unknown) => refuse(root, "Read", { file_path });

test("allows files inside the repo", () => {
  for (const file of ["src/a.js", path.join(root, "src", "a.js"), "src/../src/a.js", ".gitignore", ".github/x.yml", "..name.js"]) assert.equal(read(file), null, file);
  assert.equal(refuse(root, "Write", { file_path: "new/folder/b.js" }), null);
  assert.equal(refuse(root, "Glob", { pattern: "**/*.{js,ts}" }), null);
  assert.equal(refuse(root, "Grep", { pattern: "../anything", path: "src", glob: "*.js" }), null);
});

test("refuses files outside the repo", () => {
  for (const file of ["../repo-secret/key.txt", path.join(base, "repo-secret", "key.txt"), "C:\\Windows\\win.ini", "/etc/passwd", "\\\\server\\share\\x", "~/x", "link/key.txt", "link/new.txt", "", undefined])
    assert.ok(read(file), String(file));
  assert.ok(refuse(root, "Write", { file_path: "../new.txt" }));
  assert.ok(refuse(root, "Grep", { pattern: "x", path: ".." }));
});

test("refuses the .git folder", () => {
  for (const file of [".git/config", ".GIT/config", "src/../.git/config", ".git./config", "src/a.js:stream"]) assert.ok(read(file), file);
  assert.ok(refuse(root, "Glob", { pattern: ".git/**" }));
});

test("refuses search patterns that leave the repo", () => {
  for (const pattern of ["../**", "C:/**", "/etc/*", "{src,../x}/**", "{C:/x,src}/*", "~/x"]) assert.ok(refuse(root, "Glob", { pattern }), pattern);
  assert.ok(refuse(root, "Grep", { pattern: "x", glob: "../*" }));
});

test("refuses unknown tools", () => {
  for (const tool of ["Bash", "WebFetch", "Task", "NotebookEdit"]) assert.ok(refuse(root, tool, {}), tool);
});
