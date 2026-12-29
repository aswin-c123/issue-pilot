/** The page around the sign-in and join forms. */
export function Gate({ children }: { children: React.ReactNode }) {
  return (
    <div className="gate">
      <aside>
        <b>IssuePilot</b>
        <p>Raise an issue. Get a pull request.</p>
        <ol>
          <li>Someone raises an issue on GitHub</li>
          <li>The agent verifies it and fixes the code</li>
          <li>You check the change and merge</li>
        </ol>
      </aside>
      {children}
    </div>
  );
}
