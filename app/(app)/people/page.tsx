"use client";
import { useCallback, useEffect, useRef, useState } from "react";
import { MoneySelect } from "@/components/Parts";
import * as api from "@/lib/api";
import { formatDate, money } from "@/lib/format";
import { useSession } from "@/lib/session-context";
import type { Invite, Person } from "@/lib/types";

const LIMITS = [0, 5, 15, 30, 60, 100];

export default function PeoplePage() {
  const { me, say } = useSession();
  const [data, setData] = useState<{ people: Person[]; invites: Invite[] } | null>(null);
  const [error, setError] = useState("");
  const [link, setLink] = useState<{ title: string; url: string } | null>(null);
  const [limit, setLimit] = useState(15);
  const inviteDialog = useRef<HTMLDialogElement>(null);
  const linkDialog = useRef<HTMLDialogElement>(null);

  const load = useCallback(() => api.fetchPeople().then(setData, (e) => setError(api.errorMessage(e))), []);
  useEffect(() => void load(), [load]);

  async function attempt(action: () => Promise<unknown>, message = "") {
    setError("");
    try {
      await action();
      if (message) say(message);
    } catch (e) {
      setError(api.errorMessage(e));
    }
    await load();
  }
  const showLink = (title: string, url: string) => { setLink({ title, url }); linkDialog.current?.showModal(); };

  if (me.role !== "admin") return <div className="page"><h1>People</h1><p>Only an admin can see this page.</p></div>;
  return (
    <div className="page">
      <div className="row sp"><h1>People</h1><button className="btn go" onClick={() => inviteDialog.current?.showModal()}>Invite someone</button></div>
      {error && <p className="error" role="alert">{error}</p>}
      <p className="note">Each person sees only their own repositories, issues and runs.</p>

      {data?.people.map((p) => (
        <div key={p.username} className="person">
          <div><strong>{p.username}</strong> {p.role === "admin" && <span className="tag">Admin</span>}{p.disabled && <span className="tag">Turned off</span>}<p className="note">{money(p.spent)} used this month</p></div>
          <label className="note">Monthly limit<MoneySelect value={p.monthlyLimit} options={LIMITS} onChange={(e) => void attempt(() => api.savePerson({ ...p, monthlyLimit: Number(e.target.value) }), `New limit saved for ${p.username}`)} /></label>
          <div className="row">
            {p.username !== me.username && <>
              <button className="btn" onClick={() => void attempt(async () => showLink(`Reset link for ${p.username}`, (await api.resetPerson(p.username)).link))}>Reset password</button>
              <button className="btn" onClick={() => void attempt(() => api.savePerson({ ...p, disabled: !p.disabled }), p.disabled ? `${p.username} can sign in again` : `${p.username} is signed out and cannot sign in`)}>{p.disabled ? "Turn on" : "Turn off"}</button>
            </>}
          </div>
        </div>
      ))}

      <h2>Waiting to join</h2>
      {data?.invites.length === 0 && <p className="note">No open invites.</p>}
      {data?.invites.map((v) => (
        <div key={v.id} className="runrow">
          <div><strong>{v.name}</strong><p className="note">{v.reset ? "Password reset link" : "Invite"}, works until {formatDate(v.expiresAt)}</p></div>
          <button className="btn" onClick={() => void attempt(() => api.deleteInvite(v.id), "The link no longer works")}>Cancel link</button>
        </div>
      ))}

      <dialog ref={inviteDialog} aria-labelledby="invite-title">
        <form onSubmit={(e) => {
          e.preventDefault();
          const form = e.currentTarget;
          const name = String(new FormData(form).get("name"));
          inviteDialog.current?.close();
          void attempt(async () => { showLink(`Invite link for ${name}`, (await api.invite(name, limit)).link); form.reset(); });
        }}>
          <h2 id="invite-title">Invite someone</h2>
          <label>Name for this invite<input name="name" required maxLength={60} autoComplete="off" /></label>
          <label>Monthly spending limit<MoneySelect value={limit} options={LIMITS} onChange={(e) => setLimit(Number(e.target.value))} /></label>
          <p className="note">You get a link to send them. It works once, for 7 days. They choose their own username and password.</p>
          <div className="row"><button className="btn go">Create invite link</button><button type="button" className="btn" onClick={() => inviteDialog.current?.close()}>Cancel</button></div>
        </form>
      </dialog>

      <dialog ref={linkDialog} aria-labelledby="link-title" onClose={() => setLink(null)}>
        <div className="form">
          <h2 id="link-title">{link?.title}</h2>
          <p>Send this link to that person only. It is shown just this once.</p>
          <input readOnly aria-label="Link" value={link?.url ?? ""} onFocus={(e) => e.target.select()} />
          <div className="row">
            <button className="btn go" onClick={() => navigator.clipboard.writeText(link!.url).then(() => { linkDialog.current?.close(); say("Link copied"); }, () => setError("The link could not be copied. Select it and copy it yourself."))}>Copy link</button>
            <button className="btn" onClick={() => linkDialog.current?.close()}>Close</button>
          </div>
        </div>
      </dialog>
    </div>
  );
}
