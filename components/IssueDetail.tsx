"use client";
import { useState } from "react";
import { errorMessage } from "@/lib/api";
import { formatDate, shortName } from "@/lib/format";
import { useIssues } from "@/lib/issues-context";
import type { Issue } from "@/lib/types";
import { AgentPanel } from "./AgentPanel";

export function IssueDetail({ issue }: { issue: Issue }) {
  const { repos, select, setOpen } = useIssues();
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const archived = repos.find((r) => r.name === issue.repo)?.archived;

  async function toggleOpen() {
    setSaving(true);
    setError("");
    try {
      await setOpen(issue, !issue.open);
    } catch (e) {
      setError(errorMessage(e));
    }
    setSaving(false);
  }

  return (
    <>
      <button className="btn back" onClick={() => select(null)}>Back to issues</button>
      <h2>{issue.title}</h2>
      <p className="meta">
        {shortName(issue.repo)} #{issue.number}, opened by {issue.author} on {formatDate(issue.createdAt)}{" "}
        <span className="tag">{issue.open ? "Open" : "Closed"}</span>
        {!issue.trusted && <span className="tag">Not in your team</span>}
        {issue.labels.map((label) => <span key={label} className="tag">{label}</span>)}
      </p>
      <p className="body">{issue.body || "No description."}</p>
      <div className="row">
        {!archived && (
          <button className="btn" disabled={saving} onClick={() => void toggleOpen()}>
            {saving ? "Saving" : issue.open ? "Close issue" : "Reopen issue"}
          </button>
        )}
        <a className="btn" href={issue.url} target="_blank" rel="noreferrer">View on GitHub</a>
      </div>
      {error && <p className="error" role="alert">{error}</p>}
      <AgentPanel issue={issue} />
    </>
  );
}
