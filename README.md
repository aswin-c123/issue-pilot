# IssuePilot

A local web app that shows the issues from your GitHub repositories and lets an AI agent fix them. You assign an issue, the agent changes the code and opens a pull request, and you review and merge it.

## How it works
1. **Get latest code:** downloads a separate copy of the repository.
2. **Verify the issue:** the agent reads the code. If the issue is unclear, it stops and asks for detail.
3. **Fix the code:** the agent edits files in that copy.
4. **Run checks:** runs the command you set for the repository, if any. After a failure the agent gets up to 2 more tries.
5. **Open pull request:** pushes a new `agent/issue-...` branch. If the checks still fail, you decide.
6. **You merge:** the issue is closed.

## Safety
- The agent has no terminal, web access or GitHub token. It can only read, search and edit files.
- Every file request is checked, and anything outside the repository copy or inside `.git` is refused.
- Issue text is treated as untrusted.
- Each run stops at about $2, and only a person can merge.
- The server listens only on `127.0.0.1` and refuses requests from other websites.

Check commands run project code on your PC, including the agent's changes, so they are off until you set one.

## Run it
You need Node.js 24, Git, the [GitHub CLI](https://cli.github.com), and either a Claude Pro or Max subscription or an [API key](https://platform.claude.com). It has been developed and tested on Windows.

```
gh auth login
npm install
```

Create a file named `.env.local` with **one** of these lines:

```
CLAUDE_CODE_OAUTH_TOKEN=your-token-here
ANTHROPIC_API_KEY=your-key-here
```

For the subscription token, run this and sign in (Windows):

```
.\node_modules\@anthropic-ai\claude-agent-sdk-win32-x64\claude.exe setup-token
```

A subscription token is for your own use only. Don't run this app for other people with it; they need their own API key.

Then start the app and open http://127.0.0.1:3000.

```
npm run dev
```

## Demo
**Live demo:** https://issue-pilot-six.vercel.app

`npm run build:demo` builds a version with made-up data and no server, safe to host publicly. The real app must stay on your PC: it has no sign-in of its own.

## Test
```
npm test
```
The tests are free. The real Agent SDK runs against a pretend Claude server.

## Built with
Next.js, React, TypeScript, the Claude Agent SDK, and the GitHub REST and GraphQL APIs.

## Limits
- One user, one PC, one run at a time.
- The agent cannot see images in issues.
- Only the 100 newest issues of each repository are shown.
