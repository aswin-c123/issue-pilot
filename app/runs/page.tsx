"use client";
import Link from "next/link";
import { formatDate } from "@/lib/format";
import { useIssues } from "@/lib/issues-context";
import { STATUS_LABEL } from "@/lib/run-steps";
import { useRuns } from "@/lib/runs-context";

export default function RunsPage() {
  const { select } = useIssues();
  const { runs } = useRuns();

  return (
    <div className="page">
      <h1>Agent runs</h1>
      {runs.length === 0 && <p>No runs yet. Open an issue and assign it to the agent.</p>}
      {runs.map((run) => (
        <div key={run.id} className="runrow">
          <div>
            <strong>{run.title || run.issueId}</strong>
            <p className="note">{run.issueId}, {formatDate(run.startedAt)}. {STATUS_LABEL[run.status]}. ${run.cost.toFixed(2)}</p>
          </div>
          <Link className="btn" href="/issues" onClick={() => select(run.issueId)}>Open issue</Link>
        </div>
      ))}
    </div>
  );
}
