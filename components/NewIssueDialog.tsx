"use client";
import { useState, type RefObject } from "react";
import { errorMessage } from "@/lib/api";
import { shortName } from "@/lib/format";
import type { NewIssue, Repo } from "@/lib/types";

type Props = { ref: RefObject<HTMLDialogElement | null>; repos: Repo[]; onCreate: (issue: NewIssue) => Promise<void> };

export function NewIssueDialog({ ref, repos, onCreate }: Props) {
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  async function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault(); // stops the browser from reloading the page
    const form = event.currentTarget;
    setSaving(true);
    setError("");
    try {
      await onCreate(Object.fromEntries(new FormData(form)) as NewIssue);
      form.reset();
      ref.current?.close();
    } catch (e) {
      setError(errorMessage(e)); // the dialog stays open, so nothing you typed is lost
    }
    setSaving(false);
  }

  return (
    <dialog ref={ref} aria-labelledby="new-title">
      <form onSubmit={(e) => void submit(e)}>
        <h2 id="new-title">New issue</h2>
        <label>Repository
          <select name="repo" required defaultValue="">
            <option value="" disabled>Choose a repository</option>
            {repos.map((r) => <option key={r.name} value={r.name}>{shortName(r.name)} ({r.private ? "private" : "public"})</option>)}
          </select>
        </label>
        <label>Title<input name="title" required maxLength={256} placeholder="What is wrong?" /></label>
        <label>Description<textarea name="body" rows={6} placeholder="Steps to see the problem, and what you expected" /></label>
        {error && <p className="error" role="alert">{error}</p>}
        <div className="row">
          <button className="btn go" disabled={saving}>{saving ? "Creating" : "Create issue"}</button>
          <button type="button" className="btn" onClick={() => ref.current?.close()}>Cancel</button>
        </div>
      </form>
    </dialog>
  );
}
