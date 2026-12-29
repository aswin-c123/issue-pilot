"use client";
import { useState } from "react";
import { OpenIssue } from "@/components/Parts";
import { errorMessage } from "@/lib/api";
import { formatAgo } from "@/lib/format";
import { useSession } from "@/lib/session-context";

export default function AlertsPage() {
  const { alerts, readAlerts } = useSession();
  const [error, setError] = useState("");
  return (
    <div className="page">
      <div className="row sp">
        <h1>Alerts</h1>
        <button className="btn" disabled={!alerts?.some((a) => !a.read)} onClick={() => readAlerts().catch((e) => setError(errorMessage(e)))}>Mark all as read</button>
      </div>
      {error && <p className="error" role="alert">{error}</p>}
      {alerts?.length === 0 && <p>No alerts yet. You get one when a pull request is ready, when the agent needs you, and when a limit is near.</p>}
      {alerts?.map((alert) => (
        <div key={alert.id} className={alert.read ? "alert" : "alert new"}>
          <div>
            <strong>{alert.title}{!alert.read && <span className="sr"> (new)</span>}</strong>
            <p className="note">{alert.issueId && `${alert.issueId}. `}{alert.body}</p>
            <p className="note">{formatAgo(alert.createdAt)}</p>
          </div>
          {alert.issueId && <OpenIssue issueId={alert.issueId}>Open issue</OpenIssue>}
        </div>
      ))}
    </div>
  );
}
