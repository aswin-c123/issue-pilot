"use client";
import { useState } from "react";
import { Gate } from "@/components/Gate";
import { errorMessage, login } from "@/lib/api";

export default function LoginPage() {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const form = new FormData(event.currentTarget);
    setBusy(true);
    setError("");
    try {
      await login(String(form.get("username")), String(form.get("password")));
      location.replace("/dashboard"); // a full page load, so nothing from another person stays in memory
    } catch (e) {
      setError(errorMessage(e));
      setBusy(false);
    }
  }

  return (
    <Gate>
      <form method="post" onSubmit={(e) => void submit(e)}>
        <h1>Sign in</h1>
        <label>Username<input name="username" required maxLength={30} autoComplete="username" autoCapitalize="none" /></label>
        <label>Password<input name="password" type="password" required maxLength={256} autoComplete="current-password" /></label>
        {error && <p className="error" role="alert">{error}</p>}
        <button className="btn go" disabled={busy}>{busy ? "Signing in" : "Sign in"}</button>
        <p className="note">Only invited people can sign in. Forgot your password? Ask your admin for a reset link.</p>
      </form>
    </Gate>
  );
}
