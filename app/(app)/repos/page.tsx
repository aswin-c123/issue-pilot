"use client";
import { useEffect, useState } from "react";
import { Switch } from "@/components/Parts";
import { DEMO, errorMessage, fetchRepos, saveRepo } from "@/lib/api";
import { shortName } from "@/lib/format";
import { useSession } from "@/lib/session-context";
import type { RepoRules } from "@/lib/types";

export default function ReposPage() {
  const { me, say } = useSession();
  const [repos, setRepos] = useState<RepoRules[] | null>(null);
  const [autoAllowed, setAutoAllowed] = useState(true);
  const [notice, setNotice] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    // After connecting GitHub, the server sends you back here with a message in the address.
    const message = new URLSearchParams(location.search).get("message");
    if (message) {
      setNotice(message);
      history.replaceState(null, "", "/repos");
    }
    fetchRepos().then((data) => { setRepos(data.repos); setAutoAllowed(data.autoAllowed); }, (e) => setError(errorMessage(e)));
  }, []);

  async function save(repo: RepoRules, message: string) {
    setError("");
    try {
      const saved = await saveRepo(repo);
      setRepos((all) => all!.map((r) => (r.name === saved.name ? saved : r)));
      say(message);
    } catch (e) {
      setError(errorMessage(e));
    }
  }

  return (
    <div className="page">
      <div className="row sp">
        <h1>Repositories</h1>
        {!DEMO && <a className="btn go" href="/github/connect">{repos?.length ? "Update from GitHub" : "Connect repositories"}</a>}
      </div>
      {notice && <p className="notice" role="status">{notice}</p>}
      {error && <p className="error" role="alert">{error}</p>}
      {!autoAllowed && <p className="notice">{me.role === "admin" ? "Automatic runs are paused for everyone. You can turn them on in Settings." : "An admin paused automatic runs for everyone."}</p>}
      {repos?.length === 0 && <p>No repositories yet. GitHub will ask which ones IssuePilot may use, and you can remove access there at any time.</p>}
      {repos?.map((repo) => <Rules key={repo.name} repo={repo} save={save} />)}
    </div>
  );
}

function Rules({ repo, save }: { repo: RepoRules; save: (repo: RepoRules, message: string) => Promise<void> }) {
  const [command, setCommand] = useState(repo.checkCommand);
  const name = shortName(repo.name);
  return (
    <section className="block">
      <div className="row sp">
        <h2>{name} {repo.private && <span className="tag">Private</span>}{repo.archived && <span className="tag">Archived</span>}</h2>
        <Switch on={repo.auto} disabled={repo.archived} onChange={(auto) => void save({ ...repo, auto }, `Automatic runs are ${auto ? "on" : "off"} for ${name}`)}>Run the agent automatically</Switch>
      </div>
      {repo.auto ? (
        <>
          <div className="opts">
            <label>Start by itself for issues from
              <select value={repo.who} onChange={(e) => void save({ ...repo, who: e.target.value as RepoRules["who"] }, "Saved")}>
                <option value="team">My team</option>
                <option value="label">Only issues labelled &quot;agent&quot;</option>
              </select>
            </label>
            <label>Most automatic runs in a day
              <select value={repo.maxPerDay} onChange={(e) => void save({ ...repo, maxPerDay: Number(e.target.value) }, "Saved")}>
                {[...new Set([1, 5, 10, 20, 50, repo.maxPerDay])].sort((a, b) => a - b).map((n) => <option key={n}>{n}</option>)}
              </select>
            </label>
          </div>
          <p className="note">Issues from people outside your team wait until you press Assign to agent, or add the label &quot;agent&quot; on GitHub. Merging is always done by a person.</p>
        </>
      ) : <p className="note">The agent starts only when you press Assign to agent on an issue.</p>}
      <form className="row end" onSubmit={(e) => { e.preventDefault(); void save({ ...repo, checkCommand: command }, command.trim() ? "Check command saved" : "The agent will find the checks by itself"); }}>
        <label>Check command (optional)<input value={command} maxLength={500} placeholder="For example: npm test. Empty means the agent finds the tests itself" onChange={(e) => setCommand(e.target.value)} /></label>
        <button className="btn" disabled={command.trim() === repo.checkCommand}>Save command</button>
      </form>
    </section>
  );
}
