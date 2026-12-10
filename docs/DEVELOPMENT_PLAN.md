# CoShareLAB — Development Plan

**Status:** active
**Stack:** Go 1.x (control plane, stdlib only) + React 19 / TypeScript / Vite (console)
**Scope of this iteration:** a runnable, tested vertical slice of the platform: the complete
job lifecycle from submission to settlement, driven by a simulated Colab provider.

The product definition, constraints and UX intent come from the platform design document.
This plan translates it into implementation units that can be committed atomically.

---

## 1. What "done" means for this iteration

A user can, through the web console or the HTTP API:

1. submit a job with a template, resource policy, deadline, budget and QOS;
2. watch it get validated, priced and queued with an explainable priority and pending reason;
3. watch the scheduler claim a GPU through a provider adapter (503 / 412 / ineligible handled
   as distinct outcomes), hold a 45 second confirmation lease and start the job;
4. watch a smoke test gate the full run, then see the run accrue cost against a hard budget;
5. cancel, retry, expand the GPU set, enable fallback/migration, checkpoint or preempt;
6. read the append-only credit ledger and reconcile available / reserved / spent credits;
7. reopen the console and recover the exact state (the control plane is stateless w.r.t. the
   browser; the remote session is represented by a fenced lease).

Everything else in the design document (real Colab OAuth, object storage, NATS, PostgreSQL,
multi-tenant RBAC enforcement) is represented by a **port** — an interface with a simulated
implementation — so it can be replaced without touching domain logic.

### Explicit non-goals

- Real Google OAuth / Colab Runtime API calls.
- Persistent database. The store is in-memory behind a repository interface; restart loses state.
- Production authn/authz. A request header selects the actor; RBAC rules are data, not enforcement.
- Billing in real currency. Credits are internal, deterministic and unit-tested.

---

## 2. Architecture

```
cmd/cosharelabd            process wiring: config, store, provider, engine loop, HTTP
internal/api               HTTP transport, JSON views, middleware (pure adaptation)
internal/app               use cases: submit, actions, tick orchestration, view assembly
internal/scheduler         queue ordering, claim controller, lease manager, backfill
internal/priority          explainable multifactor priority engine
internal/ledger            append-only wallet (hold / capture / release / refund / grant)
internal/provider          adapter port + typed failures + simulated Colab adapter
internal/store             in-memory repositories (single lock, copy-on-read)
internal/events            producer/consumer broker for live SSE streams
internal/domain            entities, state machine, GPU catalog, cost estimator
web/                       React console (design system, pages, API client)
```

Dependency direction is one-way:

```
cmd → api → app → {scheduler, ledger, store, provider} → domain
```

`domain` imports nothing from the project. `ledger`, `priority` and `provider` depend only on
`domain`. `app` is the only orchestrator. This keeps the state machine, money and scheduling
rules independently testable.

### Patterns used (and why)

| Pattern | Where | Rationale |
|---|---|---|
| Factory | `store.NewMemory`, `provider.New`, `api.New`, `app.New` | composition without globals; tests inject fakes |
| Producer/consumer | `events.Broker` publishes from the app; SSE handlers consume through buffered channels | a slow browser must never stall scheduling or billing |
| Repository / port-adapter | `store.Store`, `provider.Adapter` | swap memory for Postgres / Colab without domain changes |
| State machine | `domain.Job.Transition` | illegal transitions are impossible, audit trail is automatic |
| Append-only ledger | `ledger.Service` | every credit movement is reconstructible and reconcilable |
| Value objects | `domain.CostEstimate`, `priority.Breakdown` | explainability is part of the API contract |

Occam's razor: no DI framework, no ORM, no message broker, no state library on the frontend.
The stdlib `net/http` router, one mutex-protected store and one reducer-style React context are
enough for the slice and keep the seams obvious.

---

## 3. Domain model

### Job state machine

```
DRAFT → VALIDATING → WAITING_BUDGET → QUEUED → CLAIMING → OFFERED → STARTING
      → SMOKE_TEST → RUNNING → CHECKPOINTING → FINALIZING → SUCCEEDED
```

Side branches: `QUEUED→CANCELLED`, `CLAIMING→{QUEUED,RETRYING,FAILED,WAITING_BUDGET}`,
`OFFERED→QUEUED` (lease expiry), `STARTING→RETRYING`, `SMOKE_TEST→FAILED`,
`RUNNING→{REQUEUED,PREEMPTED,EXPIRED,CANCELLED,FAILED}`, `RETRYING→QUEUED`,
`FAILED|CANCELLED|EXPIRED|SUCCEEDED→QUEUED` only through an explicit retry action.

Every transition appends a record with `from`, `to`, `reason_code`, `actor`, `timestamp`,
`session_id`, `attempt_id`, `credit_effect` and a user-facing message. The console renders
those messages verbatim, which is why the UI never says "request failed".

### Entities

- **Project** — credit boundary, concurrency limit, GPU allow-list, daily cap.
- **Job** — logical submission: template, inputs, command, resource policy, budget, scheduling.
- **Attempt** — one real execution try: GPU, account, session, fencing token, cost, exit reason.
- **Session** — remote runtime: `REQUESTED→ASSIGNED→BOOTING→READY→BUSY→STOPPING→STOPPED`,
  plus `ORPHANED`/`RECOVERING`. Always addressed by `job_id + session_id + fencing_token`.
- **Lease** — 45 s confirmation window between `acquire` and `start`; expiry releases the GPU.
- **Wallet** — `available`, `reserved`, `spent`; invariant `available + reserved + spent = granted`.
- **LedgerEntry** — immutable `GRANT|HOLD|RELEASE|CAPTURE|REFUND` with balances after the fact.

---

## 4. Scheduling and money rules

1. **Priority** (0–100), weights from the design document:
   `0.28·Age + 0.24·FairShare + 0.18·QOS + 0.12·DeadlineUrgency + 0.10·CapabilityFit
   + 0.08·BackfillFit − SizePenalty`.
   The API returns the full breakdown, not just the number.
2. **Queue position** is derived from that score; the pending reason is derived from the last
   claim report (`no eligible GPU`, `412 conflict`, `budget hold`, `high-priority ahead`, …).
3. **Claim order** follows the user's `gpu_preference`, filtered by VRAM, project allow-list and
   account eligibility. Errors are classified before any retry:
   - `503` → model temporarily out of stock, try next candidate, backoff;
   - `412` → this account already holds the same model, skip account+model;
   - ineligible / quota → permanently skip account+model for this job;
   - timeout → status probe first, never re-acquire blindly;
   - reclaimed → resume from checkpoint and requeue;
   - balance exhausted → release the hold and pause with a user action.
4. **Backoff:** 0 s, 15 s, 30 s, 60 s, 120 s, then 120 s with ±20 % jitter.
5. **Billing:** estimate at submit
   `rate × max_runtime × qos_multiplier + deploy_overhead + transfer`, hold it, capture actual
   simulated minutes while running, warn at 80 %, stop at the cap, release the remainder at
   finalize. No credits are charged while queued.
6. **Preemption** is only offered to checkpointable jobs; it checkpoints, refunds unused hold and
   requeues. Non-checkpointable jobs are never preempted.

---

## 5. API surface

| Method | Path | Purpose |
|---|---|---|
| GET | `/v1/health` | liveness + engine tick counter |
| GET | `/v1/overview` | dashboard aggregate |
| GET | `/v1/templates` | task templates with defaults |
| GET | `/v1/gpus` | catalog, rates, live inventory |
| GET | `/v1/projects` | projects and wallets |
| GET | `/v1/jobs` | jobs with derived queue/priority fields |
| POST | `/v1/jobs` | submit (validate → price → hold → queue) |
| GET | `/v1/jobs/{id}` | detail: attempts, transitions, breakdown, billing, logs |
| POST | `/v1/jobs/{id}/actions/{action}` | cancel, retry, expand-gpu, enable-fallback, enable-migration, checkpoint, preempt |
| GET | `/v1/wallet?project_id=` | wallet summary + recent entries |
| GET | `/v1/ledger?project_id=` | append-only ledger |
| GET | `/v1/admin/inventory` | accounts, sessions, orphan candidates |
| GET | `/v1/events` | SSE stream of control-plane events |

JSON is camelCase. Errors use `{ "error": { "code", "message", "action" } }` so the console can
render the next step rather than a generic failure.

---

## 6. Frontend plan

Design north star: **a quiet control room for borrowed compute** — paper-warm surfaces, ink
type, hairline instrumentation, one copper accent reserved for the live/claiming moment.

Pages (fixed navigation from the design document):

1. **Workbench** — wallet strip, live queue, GPU inventory, recent jobs, "what to do next".
2. **Submit** — 3-step wizard (source → inputs/resources → budget/review) with the candidate
   comparison table (wait, runtime, credits, success rate, recommendation).
3. **Queue** — position, pending reason, priority breakdown, one-click policy actions.
4. **Jobs** — filterable list + detail: timeline, attempt history, billing, logs.
5. **Projects** — projects, members, caps, templates.
6. **Ledger** — wallet reconciliation and entry table.
7. **Resources** — GPU catalog, rates, eligibility, connected accounts.
8. **Admin** — inventory, sessions, orphan reaper status.

Implementation rules: a single design-token stylesheet, semantic components (`Button`, `Chip`,
`Panel`, `Meter`, `Sparkline`), no second UI library, no global state framework, accessibility
first (focus rings, `aria-live` for status, 44 px targets), calm 160–240 ms easing.

---

## 7. Testing strategy

- **Unit (Go):** state machine legality, estimator math, ledger invariants (including
  over-hold/over-capture rejection), priority ordering, retry backoff, provider error mapping,
  queue positions, backfill, budget fuse at 80 %/100 %, lease expiry, fencing mismatch.
- **Integration (Go):** API-level happy path: submit → claim → smoke → run → settle; 503 → next
  candidate; 412 → account skip; insufficient budget → `WAITING_BUDGET`; cancel refunds.
- **Frontend:** Vitest + Testing Library for the API client, money/date formatters and the
  submit reducer; `tsc --noEmit` and `vite build` as the compile gate.
- **Manual:** run the daemon with `--demo`, exercise the console at desktop and 390 px widths.

---

## 8. Delivery order (atomic commits)

| # | Commit intent |
|---|---|
| 1 | `docs: add development plan and repository scaffolding` |
| 2 | `feat(domain): job state machine with guarded transitions` |
| 3 | `feat(domain): GPU catalog, templates and cost estimator` |
| 4 | `feat(ledger): append-only wallet with hold/capture/release invariants` |
| 5 | `feat(priority): explainable multifactor priority engine` |
| 6 | `feat(provider): adapter port with typed failures and simulated Colab` |
| 7 | `feat(store): in-memory repositories behind a factory` |
| 8 | `feat(scheduler): claim controller with lease, backoff and backfill` |
| 9 | `feat(app): submit/action use cases and tick orchestration` |
| 10 | `feat(api): JSON control-plane API and SSE event stream` |
| 11 | `feat(cmd): runnable daemon with demo seed data` |
| 12 | `feat(web): console shell and design tokens` |
| 13 | `feat(web): workbench, queue and job detail` |
| 14 | `feat(web): submission wizard with cost comparison` |
| 15 | `feat(web): ledger, resources and admin views` |
| 16 | `test(web): client, formatters and wizard reducer coverage` |
| 17 | `docs: README, API examples and operating notes` |

`design.md` is intentionally untracked and excluded from every commit.

---

## 9. Internationalization contract (added mid-iteration)

The product ships bilingual (Simplified Chinese / English) from day one.

- **Transport:** every endpoint accepts `?lang=zh|en` or `Accept-Language`; responses carry
  localized status, pending-reason, validation, event and ledger copy.
- **Backend copy:** lifecycle and error copy lives in `internal/i18n` as stable keys
  (`state.QUEUED`, `reason.account_conflict_412.message`, `error.budget_required.action`).
  Domain records store keys, never rendered sentences, so a language switch never rewrites history.
- **Catalog content:** template summaries, GPU positioning, QOS labels, input formats and known
  failures have zh/en entries; the API resolves them per request.
- **Frontend:** a single dictionary powers navigation, forms, tables and tooltips, with a header
  switch persisted in `localStorage`. The client sends the active language on every request and
  re-reads localized server copy when it changes.
- **Invariant:** a missing key returns the key itself, which fails visible tests rather than
  silently showing Chinese to an English user.

---

## 10. Accounts and administration (post-iteration)

The demo seed was removed. The control plane now boots with four persisted accounts — one admin
and three members — and no jobs.

- **Storage:** `internal/auth` persists salted PBKDF2 hashes in `var/accounts.json` (0600). The
  one-time plaintext report is written to `var/bootstrap-credentials.txt` and never committed.
- **Sessions:** 32-byte bearer tokens, in-memory, 12-hour TTL; logout, disable, password reset and
  delete all revoke tokens.
- **Authorization:** every `/v1` route except health and login requires a token. Members can only
  see projects where they are listed or that are public. Platform admins keep user and inventory
  administration but are **not** exempt from private-project visibility. The SSE stream and event
  list are filtered the same way.
- **Admin API:** `GET/POST /v1/admin/users`, `PATCH/DELETE /v1/admin/users/{username}` and
  `POST /v1/admin/users/{username}/reset-password`. Creating an account provisions an empty
  workspace with 100 starting credits.
- **Admin console:** dedicated tab for the user directory (create, role, disable/enable, reset,
  delete with confirmation and one-time password display), plus the existing inventory, session
  and provider pool view.
- **Invite registration (default on):** admins create hashed, expiring, use-limited invite codes;
  the public `POST /v1/auth/register` consumes a code atomically with account creation, provisions
  a workspace and signs the new member in. `-registration=false` closes the flow.
- **Frontend:** login and registration screens, stored session, automatic 401 sign-out,
  role-aware navigation, account menu, and an invite-code tab with one-time code display.

## 11. User-owned projects

Every authenticated user can create and manage their own projects.

- **Visibility:** `public` projects are discoverable and usable by every signed-in user; `private`
  projects are visible to the owner and listed members only. Existing personal workspaces are
  private.
- **Create:** `POST /v1/projects` with name, description and visibility; the creator becomes owner
  and the project receives the 100-credit onboarding grant.
- **Manage:** `PATCH /v1/projects/{id}` (rename, description, visibility) and
  `DELETE /v1/projects/{id}`. Both are owner-only — including for platform admins. A project with
  queued or running jobs cannot be deleted; finished jobs are removed with the project while ledger
  entries remain for audit.
- **Access control:** project reads, jobs, queue, wallet, ledger and events all honor public/private
  visibility and membership. Admin role does not bypass private-project visibility.
- **Collaborators:** a private project's owner can add or remove registered users by username
  (`POST/DELETE /v1/projects/{id}/members`). Public projects do not need a collaborator list.
- **Console:** create form, public/private badges, inline rename/description editor, one-click
  visibility toggle, guarded delete, collaborator chips with add/remove, and project switcher
  refresh after changes.

## 12. Admin credit accounting

Admins manage capacity, not projects.

- **System totals:** `GET /v1/admin/credits` aggregates every project wallet into
  `totalGranted / available / reserved / spent` plus the wallet count.
- **Per-user allocation:** `POST /v1/admin/users/{username}/credits` with a signed `delta` adds or
  withdraws *available* credits on the user's personal workspace. Withdrawals cannot touch reserved
  or spent credits.
- **Ledger:** positive adjustments emit `GRANT`; withdrawals emit `DEBIT`; both replay and
  reconcile. Ledger notes are localized (`ledger.adjust.add` / `ledger.adjust.remove`).
- **Console:** a Credits tab shows the system totals and a per-user table with add/withdraw
  controls, while the user directory and invite management stay separate.

## 13. Colab account authentication

- **Admin flow:** `Admin → Colab auth` shows OAuth configuration state, callback URI, scopes, runtime
  provider and connected accounts. The primary action is "Sign in with Google".
- **OAuth:** authorization code + PKCE, single-use state with a 10-minute lifetime, offline refresh
  token sealed with AES-GCM, userinfo lookup for email/name. The callback is public but state-bound.
- **Manual flow:** `manual/start` marks the state as manual; the public callback renders a page with
  the full callback URL instead of consuming the code. The admin copies that URL and `manual/complete`
  validates state/code and performs the exchange. The UI shows a copyable terminal command, the
  authorization link, the registered redirect URI and a paste field.
- **Provider registration:** a successful login registers the identity with the provider account
  admin interface. The simulated provider supports runtime add/remove; removal is refused while the
  account owns live sessions.
- **Local mode:** when no OAuth client is configured, a clearly labelled simulated connection can
  register capacity for development (`-colab-dev`, default true). It is never presented as Google
  verification.
- **Operations:** list, probe external balance/sessions, disconnect with confirmation. OAuth remains
  identity-only until a real Colab runtime adapter replaces the simulator.
- **CLI bridge:** `internal/colabcli` shells out to the official `google-colab-cli`, detects its
  version and authentication via `colab --auth <oauth2|adc> usage`, reads the active gcloud account
  for ADC, and exposes the exact install/login/verify commands. The default auth mode follows the
  CLI default (`oauth2`). `Connect CLI account` registers the
  authenticated identity without storing tokens. Env: `COLAB_CLI_BIN`, `COLAB_CLI_GCLOUD`,
  `COLAB_CLI_AUTH`, `COLAB_CLI_OAUTH_CONFIG`.
- **Real GPU smoke:** `POST /v1/admin/colab/smoke` runs `colab run --gpu T4 --timeout 300 <fixed
  MNIST script>`; the CLI auto-releases the VM. `--timeout` is the documented no-output timeout, so
  the script prints progress markers before download, training and evaluation.

## 14. Proxy pool and IP quality

- **Pool:** admins add `socks5://`, `socks5h://`, `http://` or `https://` egress proxies with an
  optional label. Passwords are masked in API responses; raw URLs stay in memory.
- **Probe:** a real dialer supports HTTP CONNECT and SOCKS5 (including username/credential auth),
  fetches JSON from `PROXY_IPINFO_URL` and records egress IP, country, city, organization, latency,
  rolling success rate and last error.
- **IP quality:** score = latency component (65 %) + success rate (35 %), with a small sub-150 ms
  bonus; grades are excellent/good/fair/poor, statuses healthy/degraded/down/untested.
- **Assignment:** every Colab account can select a proxy from the pool (or none). Deleting a proxy
  that is still assigned is refused; disconnecting an account leaves its proxy available.
- **Console:** summary strip (total/healthy/degraded/down/average), add form, sortable-feeling table
  with egress IP, geo/org, latency, success rate, quality grade, probe and guarded delete; the Colab
  account table has an inline proxy selector.

## 15. Self-service password change

- `POST /v1/auth/change-credential` (authenticated) accepts the current and new password.
- The service verifies the current password in constant time, rejects a weak (<8) or unchanged
  password, rotates the salt/hash, persists accounts, revokes every existing token and returns a
  fresh token for the caller.
- The header account menu opens a modal with current/new/confirm fields, inline validation and a
  success state. Other devices are signed out; the current device stays signed in.

## 16. Notebook workspace

- **Upload:** the console parses `.ipynb` client-side into code/markdown cells and stores it in a
  project-scoped notebook. `POST /v1/notebooks`, `PUT /v1/notebooks/{id}`, list/get/delete.
- **Kernel:** `POST /v1/notebooks/{id}/start` reserves `rate × maxRuntime + 1` (capped by the budget),
  then runs `colab --auth ... new --gpu T4 --session nb-xxxx`. Cells execute with
  `colab exec --session ... --file ...`; `stop` releases the remote session and unused hold.
- **Billing:** a background tick captures actual minutes at the GPU rate and enforces runtime and
  credit caps. If the remote stop fails, the notebook stays in the running state with an error so
  teardown can be retried; holds are not silently released.
- **Permissions:** notebook access follows project visibility (private owner/collaborators, public
  signed-in users). All project members can edit and run.

## 17. Shared folders and ACL

- **Registry:** admin-owned folders with provider `local` or `gdrive` (a mounted Drive directory),
  absolute backend path, and per-user `read`/`write` ACL.
- **Import:** `shared.Manager.ReadFile` enforces ACL, rejects traversal, absolute paths, nested paths
  and symlink escapes, caps files at 32 MB, and only serves regular files at the folder root.
- **Notebook import:** `POST /v1/notebooks/{id}/import` reads the ACL-authorized file and uploads it to
  `/content/<name>` in the running kernel.
- **Admin UI:** shared-folder creation and ACL grant/revoke; user UI only lists folders granted to
  that account. Deleting a folder removes the grant registry, not the files on disk.

## 18. GDrive CoShareLAB root and user allocations

- **Root:** `PUT /v1/admin/shared/root` stores an absolute mounted path and provider
  (`gdrive` or `local`), creating the directory if the parent mount exists. `GET` returns the root,
  configured flag and direct subdirectories.
- **Allocation:** `POST /v1/admin/shared/allocations` creates/reuses `<root>/<directory>` (defaults to
  the username), registers it as a shared folder and grants the user read/write ACL. Directory names
  reject separators, `.`/`..` and unsupported characters. Access uses the existing shared-folder
  list/import path, so allocated directories appear automatically in the user's Notebook import panel.
- **Admin UI:** Shared folders tab shows the root, mount type, existing directories, a root form and
  a user allocation form.

## 19. GDrive mount operations

- **Port:** `internal/gdrive` wraps rclone. Admin can configure remote + mount path, test the remote
  (`rclone lsd`), mount (`rclone mount --vfs-cache-mode writes --daemon`), unmount (`umount` /
  `fusermount -u`), and set the mount path as the CoShareLAB shared root.
- **Status:** rclone installed/version, configured remotes, selected remote present, mountpoint
  present (parsed from `mount`). Missing rclone/macFUSE are surfaced with install hints.
- **Safety:** remote names reject spaces/slashes, paths expand `~/`, mount/unmount are admin-only,
  operations use argument arrays, and mount failure returns rclone/log context.
- **Env:** `RCLONE_BIN`, `GDRIVE_REMOTE`, `GDRIVE_MOUNT_PATH`.
