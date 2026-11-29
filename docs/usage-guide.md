# Entropy usage guide

Entropy gives you a real terminal inside a disposable Ubuntu container that you
are allowed to break. Labs break it on purpose and check your fix as you work.
When a command fails, the AI explainer tells you why.

This guide covers running Entropy on your machine, signing in, working a lab,
and the features around it. Operators deploying to a public VM should read
[`vm-deploy.md`](vm-deploy.md) after this.

- [1. Run it](#1-run-it)
- [2. Sign in or use guest mode](#2-sign-in-or-use-guest-mode)
- [3. The workspace](#3-the-workspace)
- [4. Work a lab](#4-work-a-lab)
- [5. Modes: practice, interview, game day](#5-modes-practice-interview-game-day)
- [6. Snapshots, postmortems, and replays](#6-snapshots-postmortems-and-replays)
- [7. Write or generate a lab](#7-write-or-generate-a-lab)
- [8. Configuration reference](#8-configuration-reference)
- [9. Troubleshooting](#9-troubleshooting)

---

## 1. Run it

You need Docker with the Compose plugin. Allow Docker at least 6 GB of memory;
Ollama, Keycloak, and the observability stack all run locally.

```bash
git clone https://github.com/kelyonn/entropy.git
cd entropy
docker compose up -d --build
```

The first build takes several minutes. When it finishes, open
**http://localhost:3000**.

Check that the stack is healthy:

```bash
docker compose ps
curl -s http://127.0.0.1:3000/health
```

`docker compose ps` should list `session-manager`, `spawner`, `ai-explainer`,
and `ebpf-monitor` as `healthy`.

### AI explanations

The AI explainer uses a local Ollama model. Pull it once (about 4.7 GB):

```bash
docker compose exec ollama ollama pull llama3
```

Without the model, Entropy still works and shows prepared fallback
explanations instead of streamed ones.

### What runs where

| URL | What it is |
|---|---|
| http://localhost:3000 | The app |
| http://127.0.0.1:8087 | Keycloak (sign-in). Admin console login `admin` / `admin` |
| http://127.0.0.1:8082 | Session Manager API (the app proxies to it) |
| http://127.0.0.1:3001 | Grafana, login `admin` / `admin`, dashboard "Entropy Overview" |
| http://127.0.0.1:9090 | Prometheus |

If port 3000 is already in use, pick another port:

```bash
FRONTEND_PORT=3002 docker compose up -d --build frontend
```

Ports 3000, 3002, and 5175 are already allowed as Keycloak redirect targets. For
any other port, add it to `redirectUris` in
[`keycloak/entropy-realm.json`](../keycloak/entropy-realm.json) and recreate
Keycloak (`docker compose up -d --force-recreate keycloak`).

### Stop and reset

```bash
docker compose down          # stop, keep data
docker compose down -v       # stop and delete Postgres, snapshots, and models
```

---

## 2. Sign in or use guest mode

You do not need an account. **Start sandbox** on the start page gives you a
guest sandbox straight away.

Signing in adds:

- **Saved sessions**: a history of your sandboxes in the side panel.
- **Lab progress** that follows you across sessions instead of ending with one.
- **Ownership** of generated labs.

### Sign in

1. Select **Sign in** in the header, or **Sign in or create an account** on the
   start page.
2. Select **Sign in** to open the Keycloak sign-in page.
3. Enter your email and password. Locally, a test account is ready:

   | Email | Password |
   |---|---|
   | `user@example.com` | `entropy123` |

4. You return to Entropy. Your name appears in the header.

To make your own account, select **Create an account** instead. You only need an
email, a password, and your name. No email verification is required locally.

### What happens to a running sandbox

If you sign in while a guest sandbox is running, the sandbox stays up while you
are on the sign-in page (for up to three minutes) and moves to your account when
you come back. It then appears under **Saved sessions**.

### Staying signed in

- Reloading the page keeps you signed in.
- Access tokens refresh in the background; a long session does not drop you.
- A new tab signs you in automatically while your Keycloak session is active
  (two hours idle, ten hours at most).

### Sign out

Select **Sign out** in the header. This ends your Keycloak session and your
current sandbox, then returns you to a fresh guest sandbox.

---

## 3. The workspace

| Area | What it does |
|---|---|
| Terminal | A real interactive shell as root. `vim`, `top`, `less`, Ctrl+C, Ctrl+Z, and job control all work. Multi-line paste runs as one script. |
| Activity | Every command with its exit status and duration. |
| AI panel | Explains each failed command automatically, using what you ran just before it. Ask follow-up questions at the bottom. |
| Labs | Incidents, demos, and skills (see section 4). |
| System view | Live CPU, memory, and process count, with a **Processes** tab showing the live process tree. |
| Header | Connection status, session timer, **Save snapshot**, and sign-in. |

### Sandbox limits

Each sandbox is an isolated container with no network, 256 MB of memory, half a
CPU, and 100 processes. It ends after one hour, or after five minutes with no
activity. Closing the tab ends it within a few seconds.

Things to try, all safe here:

```bash
rm -rf /usr/lib          # then try running anything
:(){ :|:& };:            # fork bomb; watch the process count
kill -9 1                # kill PID 1
dd if=/dev/zero of=/tmp/fill bs=1M   # fill a filesystem
```

If the shell is unusable afterwards, press Enter for a new shell, or reload the
page for a new sandbox.

---

## 4. Work a lab

Open the **Labs** panel. It has three tabs:

- **Incidents**: the sandbox is broken on purpose. Diagnose and fix it.
- **Demos**: short guided walkthroughs of a failure.
- **Skills**: a learning path that orders the incidents by concept.

New to Linux? Start with **First steps: processes and signals** and
**First steps: files, disks, and permissions**.

### How a lab works

1. Select a lab and read the briefing. Starting a lab resets any lab in progress.
2. The sandbox is set up with the incident. Investigate with normal commands
   such as `ps`, `top`, `df`, `du`, and `ls -l /proc/<pid>/fd`. There is no
   systemd or `journalctl`; logs are in `/var/log` and process state is in
   `/proc`.
3. **Objectives** are checked after every command. Each one turns complete when
   the system is actually fixed, not when you type a particular command.
4. Stuck? Open **Hints**. Each hint is more specific than the last.
5. If you undo a fix, the lab tells you which objective regressed.
6. When every objective is complete, you get a **debrief** that explains the
   root cause and how it shows up in production.

### Incident catalogue

| Area | Examples |
|---|---|
| Processes | A CPU hog disguised as a kernel thread, process table exhaustion, zombies, a stopped worker |
| Storage | Disk full but nothing is there (a deleted file still held open) |
| Permissions | A locked config, permission denied on deploy |
| Memory and networking | A memory leak, a port conflict |
| Production stack | 502s after a deploy, slow queries, too many connections, debug logging flood |

Production-stack incidents run a proxy, app, database, and load generator inside
your sandbox. Use `stackctl status` to see them. These labs are judged against
service-level objectives (error rate and p95 latency), shown live under
**Production traffic**.

---

## 5. Modes: practice, interview, game day

| Mode | How to start | What changes |
|---|---|---|
| Practice | Default | Hints and the AI explainer are on. |
| Interview | Choose **Interview** under **Mode** when you open an incident | No hints or AI, a time limit, and a score out of 100 graded A to F. |
| Game day | **Start game day** in the Labs panel | Three incidents in a row sharing one error budget. Slow fixes burn budget. |

---

## 6. Snapshots, postmortems, and replays

### Snapshots

**Save snapshot** in the header saves the container filesystem and your terminal
history. **Restore snapshot** starts a fresh sandbox from it. Snapshots are kept
for 30 days. Signed-in users can restore older sessions from **Saved sessions**.

### Postmortems

After a lab, open **Postmortem** to get a Markdown write-up generated from your
recorded timeline: what broke, what you ran, and what fixed it. Edit it before
you share it.

### Replays

**Share replay link** in the postmortem copies a link that lets anyone watch your
session step by step. Replays are read-only and do not need an account.

---

## 7. Write or generate a lab

Labs are JSON specs. A complete example lives in
[`services/session-manager/labs/community/`](../services/session-manager/labs/community/).
A spec has a briefing, objectives with shell `check` commands, hints, a debrief,
a `setup` script that breaks the system, and a `referenceFix` script.

Export a built-in lab as a starting point, then validate yours in a real
sandbox:

```bash
cd services/session-manager
go run ./cmd/labctl export deleted-log > my-lab.json
go run ./cmd/labctl validate my-lab.json
```

`validate` proves three things in Docker under learner limits: the setup breaks
the objectives, the reference fix repairs them, and nothing times out. Only
validated labs are published.

In the app, **Generate a new lab with AI** (bottom of the Labs panel) asks the AI for a new incident on a topic you
choose. Generated labs go through the same validation before they appear.

---

## 8. Configuration reference

Copy `.env.example` to `.env` and change what you need. The defaults work for
local use.

| Variable | Default | Purpose |
|---|---|---|
| `FRONTEND_PORT` | `3000` | Host port for the app |
| `MAX_SESSIONS` | `100` | Concurrent sandboxes before new users queue |
| `OIDC_ISSUER_URL` | `http://127.0.0.1:8087/realms/entropy` | Token issuer. Set it to an empty value for guest-only mode. |
| `OIDC_CLIENT_ID` | `entropy-app` | Client that tokens must be issued to |
| `VITE_OIDC_URL` | `http://127.0.0.1:8087` | Keycloak URL the browser uses (build-time) |
| `KEYCLOAK_ADMIN` / `KEYCLOAK_ADMIN_PASSWORD` | `admin` / `admin` | Keycloak admin console |
| `OLLAMA_MODEL` | `llama3` | Model for explanations |
| `SANDBOX_RUNTIME` | `auto` | Set `runsc` to require gVisor (required before public exposure) |
| `ALLOWED_ORIGINS` | empty | Extra WebSocket origins, for example your public app URL |
| `EBPF_SIMULATOR_MODE` | `true` | `false` on Linux for real kernel probes |

The browser and Session Manager must agree on the Keycloak URL:
`OIDC_ISSUER_URL` must equal `VITE_OIDC_URL` + `/realms/entropy`. Changing a
`VITE_*` value needs a frontend rebuild:
`docker compose up -d --build frontend`.

### Developing the frontend

```bash
docker compose up -d
cd frontend
npm install
VITE_OIDC_URL=http://127.0.0.1:8087 VITE_OIDC_REALM=entropy VITE_OIDC_CLIENT_ID=entropy-app npm run dev
```

Open http://localhost:5175. Vite proxies `/api` and `/ws` to the Session
Manager. Leave out the `VITE_OIDC_*` variables to run guest-only.

### Tests

```bash
(cd services/session-manager && go test -race ./...)
(cd frontend && npm run build)
(cd frontend && E2E_BASE_URL=http://localhost:3000 npx playwright test)
```

---

## 9. Troubleshooting

| Symptom | Cause and fix |
|---|---|
| "port is already allocated" on start | Another stack uses the port. Set `FRONTEND_PORT`, or stop the other stack. Entropy does not publish Redis (6379) or 8080. |
| Keycloak shows "Invalid parameter: redirect_uri" | The app runs on a port or host Keycloak does not know. Add it to `redirectUris` in `keycloak/entropy-realm.json`, then `docker compose up -d --force-recreate keycloak`. |
| Sign-in returns to the app but you are still a guest | Session Manager rejected the token. Check that `OIDC_ISSUER_URL` matches the Keycloak URL in your browser's address bar during sign-in (`127.0.0.1` and `localhost` are different issuers). `docker compose logs session-manager` shows `invalid or expired token`. |
| **Sign in** is missing | The frontend was built without `VITE_OIDC_*` values. Rebuild the frontend. |
| Start page shows "Checking sign-in..." for several seconds | Keycloak is still starting (about 20 seconds after `up`). The page falls back to guest mode after 6 seconds. |
| "All sandboxes are busy" | `MAX_SESSIONS` is reached; you are queued and the page retries. |
| AI panel shows short prepared text | The Ollama model is not pulled yet. Run `docker compose exec ollama ollama pull llama3`. |
| Terminal says "using line mode" | The interactive terminal could not connect. Line mode still runs commands. Reload to retry; check `docker compose logs spawner`. |
| Sandbox ended unexpectedly | Sandboxes end after five idle minutes, one hour in total, or a few seconds after the tab closes. |
| Snapshot fails | Check `docker compose ps minio minio-init`; `minio-init` must have exited successfully. |
| Keycloak users disappeared | Keycloak has no persistent volume locally, so accounts created through **Create an account** reset when the container is recreated. The test account is re-imported each time. |

For deeper checks see [`local-ops.md`](local-ops.md) and
[`monitoring.md`](monitoring.md).
