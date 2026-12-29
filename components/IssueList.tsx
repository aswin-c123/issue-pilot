"use client";
import { formatDate, shortName } from "@/lib/format";
import { STATUS_LABEL } from "@/lib/run-steps";
import { useRuns } from "@/lib/runs-context";
import type { Issue } from "@/lib/types";

type Props = { issues: Issue[]; selectedId: string | null; onSelect: (id: string) => void };

export function IssueList({ issues, selectedId, onSelect }: Props) {
  const { runs } = useRuns();
  if (issues.length === 0) return <p className="list empty">No issues match these filters.</p>;

  return (
    <div className="list">
      {issues.map((issue) => {
        const run = runs.find((r) => r.issueId === issue.id);
        return (
          <button key={issue.id} className="item" aria-current={issue.id === selectedId} onClick={() => onSelect(issue.id)}>
            <strong>{issue.title}</strong>
            <span>{shortName(issue.repo)} #{issue.number}, {formatDate(issue.createdAt)}</span>
            {run && <em className={`status ${run.status}`}>{STATUS_LABEL[run.status]}</em>}
          </button>
        );
      })}
    </div>
  );
}
