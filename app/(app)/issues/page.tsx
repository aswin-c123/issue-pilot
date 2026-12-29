"use client";
import Link from "next/link";
import { useRef, useState } from "react";
import { IssueDetail } from "@/components/IssueDetail";
import { IssueList } from "@/components/IssueList";
import { NewIssueDialog } from "@/components/NewIssueDialog";
import { formatTime, shortName } from "@/lib/format";
import { useIssues } from "@/lib/issues-context";

export default function IssuesPage() {
  const { repos, issues, selectedId, loading, error, updatedAt, select, refresh, create } = useIssues();
  const selected = issues?.find((i) => i.id === selectedId);

  // Only this page needs the filters, so they live here and not in the shared state.
  const [repo, setRepo] = useState("");
  const [showOpen, setShowOpen] = useState(selected?.open ?? true);
  const [search, setSearch] = useState("");
  const dialog = useRef<HTMLDialogElement>(null);

  // Worked out from the state on every render, so it can never be out of date.
  const inRepo = (issues ?? []).filter((i) => !repo || i.repo === repo);
  const visible = inRepo.filter((i) => i.open === showOpen && i.title.toLowerCase().includes(search.trim().toLowerCase()));
  const writable = repos.filter((r) => !r.archived);
  const hasMore = repos.some((r) => r.hasMore && (!repo || r.name === repo));

  return (
    <div className={selected ? "issues open" : "issues"}>
      <section className="left">
        <div className="top">
          <div className="row sp">
            <h1>Issues</h1>
            <button className="btn go" disabled={writable.length === 0} onClick={() => dialog.current?.showModal()}>New issue</button>
          </div>
          <select aria-label="Repository" value={repo} onChange={(e) => setRepo(e.target.value)}>
            <option value="">All repositories</option>
            {repos.map((r) => <option key={r.name} value={r.name}>{shortName(r.name)}</option>)}
          </select>
          <input type="search" aria-label="Search issues" placeholder="Search issues" value={search} onChange={(e) => setSearch(e.target.value)} />
          <div className="row sp">
            <div className="tabs">
              <button aria-pressed={showOpen} onClick={() => setShowOpen(true)}>Open {issues && inRepo.filter((i) => i.open).length}</button>
              <button aria-pressed={!showOpen} onClick={() => setShowOpen(false)}>Closed {issues && inRepo.filter((i) => !i.open).length}</button>
            </div>
            <button className="btn" disabled={loading} onClick={() => void refresh()}>{loading ? "Loading" : "Refresh"}</button>
          </div>
          {updatedAt && <p className="note">Updated at {formatTime(updatedAt)}.{hasMore && " Only the 100 newest issues of each repository are shown."}</p>}
          {error && <p className="error" role="alert">{error}</p>}
        </div>
        {issues ? <IssueList issues={visible} selectedId={selectedId} onSelect={select} /> : <p className="list empty">{loading ? "Loading your issues from GitHub" : "Your issues could not be loaded."}</p>}
      </section>

      <section className="detail">
        {selected ? <IssueDetail key={selected.id} issue={selected} />
          : issues && repos.length === 0 ? <><p className="meta">Connect a repository to see its issues here.</p><Link className="btn" href="/repos">Go to repositories</Link></>
          : <p className="meta">Choose an issue to see it here.</p>}
      </section>

      <NewIssueDialog
        ref={dialog}
        repos={writable}
        onCreate={async (issue) => {
          await create(issue);
          setRepo("");
          setSearch("");
          setShowOpen(true);
        }}
      />
    </div>
  );
}
