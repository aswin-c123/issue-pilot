# IssuePilot

IssuePilot shows the issues from your GitHub repositories and lets an AI agent fix them. When an issue is raised, the agent gets the latest code, verifies the issue, fixes it and opens a pull request. A person reviews it and merges, and the issue is closed.

**[Try the live demo](https://issue-pilot-c123-demo.vercel.app)**: no sign-in needed. It uses made-up data, so you can click everything.

The real app runs at [issue-pilot-six.vercel.app](https://issue-pilot-six.vercel.app), with sign-in by invitation.

![Dashboard with results, runs in progress and issues that need a person](docs/images/dashboard.png)

**Built with:** Go, PostgreSQL, Redis, Next.js, React, TypeScript, Claude Managed Agents, the GitHub API, Docker and Vercel.

## What it does
- **Invited people only.** An admin sends invite links. People sign in with a username and password.
- **Automatic runs.** An on/off switch for each repository, and one for everything. They are off until you turn them on.
- **Many runs at once.** Extra runs wait in a queue.
- **Dashboard and alerts.** Results, time and spending, and what needs a person. Alerts can also go out by email.
- **Spending limits.** For each run, each person and everyone together.

## Screenshots
| Check the fix, then merge | Many runs at once |
|---|---|
| ![An issue with the agent's change and the merge button](docs/images/review.png) | ![Runs working, waiting and finished](docs/images/runs.png) |

| Automatic runs for each repository |
|---|
| ![Repository settings with a switch for automatic runs](docs/images/repositories.png) |

All data in the pictures is made up.

## Architecture
![The browser calls one Go server, which uses PostgreSQL, Redis, GitHub and Claude](docs/images/architecture.png)

## How a run works
1. A run is saved in Postgres, and its ID goes into a Redis list.
2. A free worker takes it and starts a Claude session with a read-only copy of the repository.
3. The agent verifies the issue. If it is unclear, it stops and asks for detail.
4. It changes the code, runs the tests and hands back a patch.
5. The server checks the patch, pushes a new branch and opens the pull request.
6. You merge. Only a person can.

## Status
- The server, database, queue, sign-in and GitHub connection are online.
- The agent of this version is tested with pretend GitHub and Claude servers. It still needs its first real run online.
- The first version, which runs on one PC, has fixed real issues and opened pull requests. Its code is in the tag [`v1-local`](https://github.com/aswin-c123/issue-pilot/tree/v1-local).

## Safety
- The agent never gets permission to write to GitHub. Its access is read-only, for one repository.
- Patches that change GitHub workflows, or add links or submodules, are refused.
- Automatic runs start only for issues from the owner, members and collaborators, or when someone adds the `agent` label.
- The server never runs a repository's code. Tests run in the sandbox.
- Passwords are stored with argon2id. Each person sees only their own repositories, issues and runs.
- Merging works only for the exact version you reviewed.

## Try it on your PC
You need Node.js 24, Go 1.27, Git and Docker. This uses sample issues and a pretend agent, so nothing is sent to GitHub or Claude and it costs nothing.

```
docker compose up -d
npm install
npm run build
cd server
go run . admin
go run .
```

`go run . admin` prints a link. Start the server with the last command, then open the link to create your account.

To work on the screens only, run `npm run dev`. It uses made-up data and needs no server.

## Put it online with Vercel
Vercel builds the `Dockerfile` and runs the Go server. It only runs while it answers a request, so the queue is worked on in slices of about four minutes: each slice asks for the next one, and an unfinished run continues in the same Claude session.

1. In the Vercel project, open *Storage* and add a Postgres database (Neon) and a Redis database (Upstash). Vercel fills in their addresses by itself.
2. Create a GitHub App as described below, with your Vercel address.
3. Add these environment variables for *Production*: `PORT=8080`, `TRUST_PROXY=1`, `PUBLIC_URL` (your https address), `CRON_SECRET` (a long random text), the `GITHUB_APP_` values from `.env.example`, `GITHUB_APP_PRIVATE_KEY` (the text of the `.pem` file), and later `ANTHROPIC_API_KEY`, `CLAUDE_AGENT_ID` and `CLAUDE_ENVIRONMENT_ID`.
4. Deploy, open the address once, and find the link for your admin account in the project's *Logs*.

To get the two Claude IDs, run `go run . setup-agent` in `server` with `ANTHROPIC_API_KEY` set.

## Put it online on your own server
You need a small server with Docker, a domain that points to it, and Claude API credit.

1. **Create a GitHub App** (GitHub settings, Developer settings, GitHub Apps):
   - Callback URL: `https://YOUR-DOMAIN/github/callback`
   - Tick *Request user authorization (OAuth) during installation*
   - Webhook URL: `https://YOUR-DOMAIN/webhooks/github`, with a long random secret
   - Repository permissions: Contents, Issues and Pull requests, all *Read and write*
   - Events: *Issues* and *Pull request*
   - Where can this GitHub App be installed: *Any account*, so the people you invite can use it too
   - Create a client secret and a private key
2. **On the server**, copy the project, then copy `.env.example` to `.env.production` and fill it in. Save the private key as `github-app.pem` in the project folder. The app must be able to read it: `sudo chown 10001 github-app.pem && sudo chmod 400 github-app.pem`
3. **Build it and create the Claude agent once.** Put the two IDs this prints into `.env.production`:
   ```
   docker build -t issue-pilot .
   docker run --rm --env-file .env.production issue-pilot setup-agent
   ```
4. **Start it, then create your admin account:**
   ```
   docker compose --env-file .env.production -f deploy/compose.yml up -d --build
   docker compose --env-file .env.production -f deploy/compose.yml exec app server admin
   ```

Caddy gets the HTTPS certificate by itself. The database is saved to `backups/` every day and kept for two weeks. Copy that folder to another place too.

To restore a backup, stop the app and run:
```
docker compose --env-file .env.production -f deploy/compose.yml exec backup pg_restore --clean --if-exists -d pilot /backups/FILE.dump
```

## Test
```
docker compose up -d
cd server
go test ./...
```
The tests use real Postgres and Redis, and pretend GitHub and Claude servers. They are free.

## Where things are
| Folder | What is in it |
|---|---|
| `app`, `components`, `lib` | The screens (Next.js, React, TypeScript). `lib/api.ts` is the only file that calls the server |
| `server/internal/web` | API, sign-in and GitHub webhook |
| `server/internal/runner` | The workers |
| `server/internal/queue` | The Redis queue |
| `server/internal/store` | Everything saved in Postgres |
| `server/internal/github`, `agent` | Talking to GitHub and to Claude |
| `deploy` | The production setup |

## Limits
- A repository belongs to one person in IssuePilot.
- The agent cannot see images in issues.
- Only the 100 newest issues of each repository are shown.
- Claude Managed Agents is in beta.
