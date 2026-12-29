"use client";
import { useState } from "react";
import { OpenIssue, Slots } from "@/components/Parts";
import { errorMessage } from "@/lib/api";
import { formatAgo, money, shortName } from "@/lib/format";
import { isActive, statusLabel } from "@/lib/run-steps";
import { useRuns } from "@/lib/runs-context";
import type { Run } from "@/lib/types";

const place = (run: Run) => `${shortName(run.repo)} #${run.number}`;

export default function RunsPage() {
  const { runs, loaded, change } = useRuns();
  const [error, setError] = useState("");
  const queue = runs.filter((r) => r.status === "queued").sort((a, b) => a.position - b.position);
  const finished = runs.filter((r) => !isActive(r));
  const working = runs.some((r) => r.status === "running");

  return (
    <div className="page">
      <h1>Agent runs</h1>
      {error && <p className="error" role="alert">{error}</p>}
      {loaded && runs.length === 0 && <p>No runs yet. Open an issue and assign it to the agent, or turn on automatic runs for a repository.</p>}
      {working && <><h2>Working now</h2><Slots runs={runs} places={0} busy={0} /></>}
      {queue.length > 0 && <h2>Waiting in the queue</h2>}
      {queue.map((run) => (
        <div key={run.id} className="runrow">
          <div><strong>{run.title}</strong><p className="note">{place(run)}. Number {run.position} in the queue, {run.auto ? "started automatically" : "started by you"}</p></div>
          <button className="btn" onClick={() => { setError(""); change(run.id, "stop").catch((e) => setError(errorMessage(e))); }}>Remove from queue</button>
        </div>
      ))}
      {finished.length > 0 && <h2>Finished</h2>}
      {finished.map((run) => (
        <div key={run.id} className="runrow">
          <div>
            <strong>{run.title}</strong>
            <p className="note">{place(run)}, {formatAgo(run.createdAt)}, {money(run.cost)}{run.auto && ", started automatically"}</p>
            <em className={`status ${run.status}`}>{statusLabel(run)}</em>
          </div>
          <OpenIssue issueId={run.issueId}>Open issue</OpenIssue>
        </div>
      ))}
    </div>
  );
}
