"use client";
import { useEffect, useState } from "react";
import { errorMessage } from "@/lib/api";
import { useIssues } from "@/lib/issues-context";
import { STATUS_LABEL, STEPS } from "@/lib/run-steps";
import { useRuns } from "@/lib/runs-context";
import type { Issue, Run } from "@/lib/types";

export function AgentPanel({ issue }: { issue: Issue }) {
  const { runs, hasKey, start, change } = useRuns();
  const { refresh } = useIssues();
  const [detail, setDetail] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const run = runs.find((r) => r.issueId === issue.id); // newest first
  const working = run?.status === "running";
  const canAssign = issue.open && !working && run?.status !== "fixed" && run?.status !== "review";
  if (!run && !issue.open) return null;

  // You may have merged or closed the pull request on GitHub, so ask when this issue is opened.
  const inReview = run?.status === "review" ? run.id : null;
  useEffect(() => {
    if (inReview) change(inReview, "sync").catch(() => {}); // not important enough for an error message
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [inReview]);

  async function attempt(action: () => Promise<void>) {
    setBusy(true);
    setError("");
    try {
      await action();
    } catch (e) {
      setError(errorMessage(e));
    }
    setBusy(false);
  }

  return (
    <section className="agent">
      <h3>{run ? STATUS_LABEL[run.status] : "Let the agent fix this"}</h3>
      {run && <Steps run={run} />}
      {!run && <p>It downloads the latest code to this PC, verifies the issue, fixes it and opens a pull request on GitHub. You review it, and only you can merge.</p>}
      {run?.message && <p className="body-text">{run.message}</p>}
      {run?.diff && <Diff text={run.diff} />}
      {run?.checks === "failed" && run.checkOutput && run.status === "fixed" && (
        <>
          <p className="error">The checks failed. Look at the output before you send these changes to GitHub.</p>
          <pre aria-label="Check output" tabIndex={0}><span>{run.checkOutput}</span></pre>
        </>
      )}
      {run?.status === "review" && <p className="note">{run.checks === "passed" ? "The checks passed." : run.checks === "failed" ? "The checks failed." : "No checks were run. You can set a check command in Settings."} Merging changes your main code and closes this issue.</p>}

      {canAssign && (
        <label>Extra detail for the agent (optional)
          <textarea rows={3} maxLength={5000} value={detail} onChange={(e) => setDetail(e.target.value)} placeholder="Anything the issue does not say. The agent cannot see images." />
        </label>
      )}
      {canAssign && hasKey === false && <p>To use the agent, add your Anthropic API key to the file <code>.env.local</code> in the <code>issue-pilot</code> folder.</p>}
      {error && <p className="error" role="alert">{error}</p>}
      <div className="row">
        {canAssign && (
          <button className="btn go" disabled={busy || !hasKey} onClick={() => void attempt(() => start(issue, detail))}>
            {run ? "Try again" : "Assign to agent"}
          </button>
        )}
        {working && <button className="btn" disabled={busy} onClick={() => void attempt(() => change(run.id, "stop"))}>Stop agent</button>}
        {run?.status === "review" && <button className="btn go" disabled={busy} onClick={() => void attempt(async () => { await change(run.id, "merge"); await refresh(); })}>{busy ? "Merging" : "Merge and close issue"}</button>}
        {run?.pr && <a className="btn" href={run.pr.url} target="_blank" rel="noreferrer">View pull request #{run.pr.number}</a>}
        {run?.status === "fixed" && <button className="btn go" disabled={busy} onClick={() => void attempt(() => change(run.id, "submit"))}>{busy ? "Working" : run.checks === "failed" ? "Open pull request anyway" : "Open pull request"}</button>}
        {run?.status === "fixed" && <button className="btn" disabled={busy} onClick={() => void attempt(() => change(run.id, "discard"))}>Discard changes</button>}
      </div>

      {run && run.log.length > 0 && (
        <details open={working}>
          <summary>What the agent did</summary>
          <ul className="log">{run.log.map((line, index) => <li key={index}>{line}</li>)}</ul>
        </details>
      )}
      {run && !working && <p className="note">Cost: {run.status === "stopped" ? "at least " : "about "}${run.cost.toFixed(2)}</p>}
    </section>
  );
}

function Steps({ run }: { run: Run }) {
  return (
    <ol className="steps">
      {STEPS.map((name, index) => (
        <li key={name} className={index < run.step ? "done" : index === run.step && run.status !== "fixed" && run.status !== "discarded" ? `now ${run.status}` : ""}>{name}</li>
      ))}
    </ol>
  );
}

function lineClass(line: string) {
  if (/^(diff |index |--- |\+\+\+ |@@|new file|deleted file)/.test(line)) return "file";
  return line[0] === "+" ? "added" : line[0] === "-" ? "removed" : "";
}

function Diff({ text }: { text: string }) {
  return (
    <pre aria-label="Code changes" tabIndex={0}>
      {text.trimEnd().split("\n").map((line, index) => <span key={index} className={lineClass(line)}>{line || " "}</span>)}
    </pre>
  );
}
