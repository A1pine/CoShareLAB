# CoShareLAB

A multi-tenant GPU job control plane for borrowed Colab capacity. Users express intent —
task, resources, deadline, budget — and the platform prices it, queues it fairly, claims a GPU,
runs a smoke test, settles actual usage and explains every step in Chinese or English.

This repository is a runnable vertical slice: a Go control plane with a simulated Colab
provider, a bilingual React console, and tests for the rules that must not be guessed —
state transitions, credit invariants, claiming errors, leases and budget fuses.

```
┌──────────────┐      ┌─────────────────────────────────────────────┐
│ React console│─────▶│ Go control plane                            │
│ zh / en      │ HTTP │ api → app → {scheduler, ledger, store}       │
└──────────────┘ SSE  │              ↘ provider.Adapter (simulated) │
                      └─────────────────────────────────────────────┘
```

## Quick start

Requirements: Go 1.24+, Node 20+.

```sh
# terminal 1 — control plane on :8080
go run ./cmd/cosharelabd

# terminal 2 — console on :5173 (proxies /v1 to :8080)
cd web
npm install
npm run dev
```

On first boot the daemon creates four accounts — one admin and three members — and writes their
generated passwords only to `var/bootstrap-credentials.txt` (mode 0600) on the backend host.
The startup log records usernames, roles and that file path, never the passwords. Read the file
locally, then remove it after the first sign-in. Account hashes live in `var/accounts.json`.
No demo projects or jobs are created: each account receives its own empty workspace with
100 starting credits.

Admin → Shared folders includes a **GDrive mount** panel: configure the rclone remote and mount path,
test the remote, mount/unmount and use the mount as the CoShareLAB root. rclone plus macFUSE (macOS)
or fuse3 (Linux) must be installed on the backend host; env: `RCLONE_BIN`, `GDRIVE_REMOTE`,
`GDRIVE_MOUNT_PATH`.

The console also ships a **Notebook workspace**: upload an `.ipynb`, start a real
Colab GPU kernel through the authenticated CLI, run cells manually, import files from
ACL-controlled shared folders and stop the kernel to release the machine. A real T4 run is recorded in
[`docs/E2E_NOTEBOOK.md`](docs/E2E_NOTEBOOK.md).

Open <http://localhost:5173>, sign in, and use **Admin → Users & accounts** to create, disable,
re-role, reset or delete accounts. **Admin → Credits** shows platform totals and adjusts each user's
personal credits; **Admin → Invite codes** issues registration codes. **Admin → Colab auth** connects
managed Google accounts, probes their external balance and disconnects them. **Admin → Proxy pool**
manages SOCKS5/HTTP egress proxies, probes their public IP, latency and reliability, and assigns one
to each Colab account. Admins do not administer
other users' projects. `var/` is intentionally untracked.

### Google/Colab authorization

Set these environment variables and restart the backend to enable the real OAuth button:

```sh
COLAB_OAUTH_CLIENT_ID=...apps.googleusercontent.com
COLAB_OAUTH_CLIENT_SECRET=...
COLAB_OAUTH_REDIRECT_URL=http://127.0.0.1:8081/v1/admin/colab/callback
COLAB_CONSOLE_URL=http://127.0.0.1:5173/admin
# optional: COLAB_OAUTH_SCOPES=openid,email,profile
```

The flow is OAuth 2.0 authorization code + PKCE with a single-use state; the user's credential never reaches
the platform.

The same tab also detects the official `google-colab-cli` installed on the backend host. It shows
whether the CLI is installed/authenticated, the exact install + login commands, its usage output, and
a **Connect CLI account** action. Supported modes are `adc` (gcloud application-default credentials)
and `oauth2` (optionally with `COLAB_CLI_OAUTH_CONFIG`). The CLI owns its token; CoShareLAB stores only
the identity metadata.

For browsers or remote hosts that cannot reach the callback, use **Manual authentication** in the same
tab: CoShareLAB shows the terminal command, the authorization link and the registered callback URL;
after Google sign-in the callback page displays the full redirect URL with a copy button. Paste that
URL back into the console and the backend exchanges the code for tokens.

- `POST /v1/admin/colab/manual/start` returns `authorizationUrl`, `callbackUrl` and a platform command.
- `POST /v1/admin/colab/manual/complete` accepts the pasted callback URL and validates its
  `code` + single-use `state` before exchanging it. Proxy probing uses `PROXY_IPINFO_URL` (default `https://ipinfo.io/json`) via the proxy;
quality combines latency and rolling success rate, and the pool shows egress IP, geo/org and grade. OAuth verifies identity and registers the account with the provider. This iteration's
runtime is still the simulated provider, so the panel labels that limitation explicitly. When no
OAuth client exists, `-colab-dev` (default on) exposes an explicitly **simulated** connection so the
probe/list/disconnect workflow can be exercised locally.

**Self-registration is enabled by default and requires an invite code.** Admins create codes under
**Admin → Invite codes** (uses, expiry, note); the full code is shown once and only its hash is
stored. The login screen exposes a "Create an account" flow that consumes the code and provisions
a personal workspace. Disable the flow with `-registration=false`.

Production-style single binary:

```sh
cd web && npm run build
cd .. && go build -o bin/cosharelabd ./cmd/cosharelabd
./bin/cosharelabd -addr :8080 -static web/dist
```

Flags: `-addr`, `-static`, `-tick` (real interval, default 900 ms), `-step` (simulated time per
tick, default 30 s), `-provider`, `-accounts`, `-credentials`, `-registration` (default true),
`-colab-dev` (default true). CLI bridge env: `COLAB_CLI_BIN`, `COLAB_CLI_GCLOUD`,
`COLAB_CLI_AUTH` (`oauth2` default, or `adc`), `COLAB_CLI_OAUTH_CONFIG`. The admin smoke test
runs a fixed MNIST script with `colab run --gpu T4`; `--timeout` is the CLI's no-output timeout, and
the VM is auto-released when the script exits. A real T4 run is recorded in
[`docs/E2E_REAL_GPU.md`](docs/E2E_REAL_GPU.md).

The API is same-origin by default and sends `X-Content-Type-Options`, `X-Frame-Options`,
`Referrer-Policy` and `Permissions-Policy` headers. If the console is served from a different
origin, set `CORS_ALLOWED_ORIGIN` to that exact origin (or `*` only in a trusted lab) and restart.
The built console also serves a self-only Content-Security-Policy.

If port 8080 is taken, start the API with `-addr :8081` and the console with
`VITE_API_TARGET=http://127.0.0.1:8081 npm run dev`.

## What the slice proves

| Rule | Where it is enforced | Where it is tested |
|---|---|---|
| Illegal job transitions are impossible | `domain.Job.ApplyTransition` | `domain/state_test.go` |
| A faster card can be cheaper overall | `domain.Catalog.Estimate` | `domain/catalog_test.go` |
| Credits cannot be oversubscribed | append-only `ledger.Service` | `ledger/ledger_test.go` |
| Priority is explainable, not a black box | `priority.Compute` | `priority/priority_test.go` |
| 503 / 412 / ineligible / balance are distinct | `provider.Error` + scheduler claim | `provider/simulator_test.go` |
| A lease expires and returns the GPU | `app.settleLeases` | `app/lifecycle_test.go` |
| Budget warns at 80 %, hard-stops at 100 % | `app.runStep` | `app/lifecycle_test.go` |
| Cancelling before start refunds fully | `app.cancelLocked` | `app/lifecycle_test.go` |
| English and Chinese never fall back to a raw key | `i18n.Bundle` | `i18n/i18n_test.go` |
| Passwords are salted PBKDF2 hashes, never plaintext | `auth.LoadOrCreate` | `auth/auth_test.go` |
| Disabling or deleting an account revokes its token | `auth.UpdateUser` / `DeleteUser` | `auth/auth_test.go` |
| Users only reach their own projects and jobs | `api.canAccessProject` | `api/server_test.go` |
| Only admins can open the user directory | `api.requireAdmin` | `api/server_test.go` |
| Invite codes are hashed, expiring and use-limited | `auth.CreateInvite` / `Register` | `auth/auth_test.go` |
| Self-registration is closed when disabled | `auth.ErrRegistrationClosed` | `auth/auth_test.go` |
| Public projects are visible to all; private only to owner/members (admins included) | `api.canAccessProject` | `api/server_test.go` |
| Only a project's owner can rename, re-scope or delete it | `app.UpdateUserProject` / `DeleteUserProject` | `app/project_test.go` |
| Projects with queued or running jobs cannot be deleted | `app.DeleteUserProject` | `app/project_test.go` |
| Private projects can add/remove collaborators (owner only) | `app.AddProjectMember` / `RemoveProjectMember` | `app/project_test.go` |
| Admins manage credits, not other users' projects | `api.canAccessProject` + owner checks | `api/server_test.go` |
| Credit adjustments never touch reserved/spent | `ledger.Adjust` | `ledger/ledger_test.go` |
| Password changes verify the old password and rotate every token | `auth.ChangePassword` | `auth/auth_test.go` |
| Colab OAuth uses PKCE and a single-use state | `colabauth.Start` / `Complete` | `colabauth/colabauth_test.go` |
| Manual callback links are state-bound and single-use | `colabauth.StartManual` / `ManualState` | `colabauth/colabauth_test.go` |
| CLI detection renders install/login/verify commands | `colabcli.Service.Status` | `colabcli/colabcli_test.go` |
| Notebook start holds credits and minutes are captured | `notebook.Manager.Start` / `billLocked` | `notebook/notebook_test.go` |
| Stopping a notebook releases the kernel and remaining hold | `notebook.Manager.Stop` | `notebook/notebook_test.go` |
| Shared-folder ACL gates listing and import | `shared.Manager` | `shared/shared_test.go` |
| Path traversal and symlink escapes are rejected | `shared.Manager.ReadFile` | `shared/shared_test.go` |
| Disconnecting an account with live sessions is refused | `colabauth.Disconnect` | `colabauth/colabauth_test.go` |
| SOCKS5/HTTP proxies are validated and credentials masked | `proxy.Manager.Add` | `proxy/proxy_test.go` |
| Proxy quality reflects latency and success rate | `proxy.Manager.Test` | `proxy/proxy_test.go` |
| No accessible project never falls back to an arbitrary project | `api.resolveProjectID` | `api/hardening_test.go` |
| Hard budget fuse cannot be disabled with `autoStopAtLimit=false` | `app.prepare` / `runStep` | `app/hardening_test.go` |
| Expanding GPU candidates re-holds the extra credits | `app.expandGPULocked` | `app/hardening_test.go` |
| Urgent QOS requires the project owner or a platform admin | `app.prepare` | `app/hardening_test.go` |
| Removed members stop receiving project SSE events | `api.handleEventStream` | `api/hardening_test.go` |
| Notebook GPU, runtime and credit limits are locked while the kernel runs | `notebook.Manager.Update` | `notebook/notebook_test.go` |

## API

All endpoints except `/v1/health` and `/v1/auth/login` require
`Authorization: Bearer <token>`. Tokens last 12 hours and are revoked on logout, disable, reset
or delete. Errors are `{ "error": { "code", "message", "action", "field" } }` so the UI can show
the next step instead of a generic failure. `?lang=zh|en` / `Accept-Language` selects copy.

```sh
TOKEN=$(curl -s -X POST localhost:8080/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"<from var/bootstrap-credentials.txt>"}' \
  | jq -r .token)

curl -H "Authorization: Bearer $TOKEN" 'localhost:8080/v1/overview?lang=en'
curl -H "Authorization: Bearer $TOKEN" 'localhost:8080/v1/admin/users'
curl -H "Authorization: Bearer $TOKEN" 'localhost:8080/v1/templates?lang=zh'

curl -X POST localhost:8080/v1/projects -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"name":"Reel 2027","visibility":"public","description":"shared post"}'
curl -X PATCH localhost:8080/v1/projects/<id> -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"name":"Renamed","visibility":"private"}'
curl -X DELETE localhost:8080/v1/projects/<id> -H "Authorization: Bearer $TOKEN"
curl -X POST localhost:8080/v1/projects/<id>/members -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"username":"mei"}'
curl -X DELETE localhost:8080/v1/projects/<id>/members/mei -H "Authorization: Bearer $TOKEN"

curl -H "Authorization: Bearer $TOKEN" 'localhost:8080/v1/admin/credits'
curl -X POST localhost:8080/v1/admin/users/lin/credits -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -d '{"delta":50}'    # negative withdraws

curl -X POST localhost:8080/v1/jobs \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' -H 'X-CoShare-User: u_lin' \
  -d '{
    "projectId": "proj_northlight",
    "templateId": "video_super_resolution",
    "displayName": "Reel 05",
    "resource": { "gpuPreference": ["L4","A100","T4"], "minVramGb": 24,
                  "allowFallback": true, "maxWaitMinutes": 30 },
    "execution": { "command": "python run_super_resolution.py",
                   "maxRuntimeMinutes": 60, "smokeTestSeconds": 2,
                   "checkpointIntervalMinutes": 5 },
    "budget": { "maxCredits": 8, "warningThreshold": 0.8, "autoStopAtLimit": true },
    "scheduling": { "qos": "standard" }
  }'

curl -X POST -H "Authorization: Bearer $TOKEN" localhost:8080/v1/jobs/<id>/actions/cancel
curl -H "Authorization: Bearer $TOKEN" 'localhost:8080/v1/events/stream?lang=en'   # SSE
```

Full route list is in [`docs/DEVELOPMENT_PLAN.md`](docs/DEVELOPMENT_PLAN.md).

## Job lifecycle

```
DRAFT → VALIDATING → WAITING_BUDGET → QUEUED → CLAIMING → OFFERED → STARTING
      → SMOKE_TEST → RUNNING → CHECKPOINTING → FINALIZING → SUCCEEDED
```

Side branches cover lease expiry (`OFFERED → QUEUED`), reclaim (`RUNNING → REQUEUED`),
preemption (`RUNNING → PREEMPTED → QUEUED`), budget hard stop, failure and cancellation.
Every transition stores a reason key, actor, timestamp, session/attempt and credit effect.

## Scheduling and credits

- Priority = `0.28·Age + 0.24·FairShare + 0.18·QOS + 0.12·DeadlineUrgency
  + 0.10·CapabilityFit + 0.08·BackfillFit − SizePenalty`; the breakdown is returned by the API.
- Claim order follows `gpu_preference`, filtered by VRAM, project allow-list and account
  eligibility. Backoff is `0, 15, 30, 60, 120 s`, then `120 s ±20 %`.
- `503` tries the next model; `412` skips account+model; ineligible/quota is permanent;
  external balance exhaustion releases the hold and pauses; a stale fencing token can never
  stop a session.
- Submit holds `min(budget, rate × max_runtime + deploy + transfer)`. Running captures actual
  simulated minutes, warns at the configured threshold, hard-stops at the cap and releases the
  remainder at finalize. Queued time is free.

## Internationalization

- `internal/i18n` owns statuses, pending reasons, validation errors, event copy, ledger notes,
  template summaries, GPU positioning and QOS labels in zh/en.
- Domain records store keys (e.g. `reason.lease_expired.message`), never rendered sentences.
- Catalog content is resolved per request; the console sends the active language and shows a
  `中 / EN` switch that persists in `localStorage`.
- A missing key returns the key itself, so tests catch gaps instead of silently showing Chinese.

## Layout

```
cmd/cosharelabd        process wiring, account bootstrap, scheduler loop
internal/api           HTTP/SSE transport and error envelope
internal/app           use cases, tick orchestration, view projection
internal/scheduler     queue planning, fenced claiming, backoff
internal/priority      explainable multifactor formula
internal/auth          accounts, PBKDF2 hashes, bearer tokens
internal/ledger        append-only wallets and reconciliation
internal/provider      adapter port + deterministic Colab simulator
internal/store         in-memory repositories behind a factory
internal/events        producer/consumer broker feeding SSE clients
internal/domain        entities, state machine, catalog, estimator
internal/i18n          bilingual copy catalog
web/                   React 19 + TypeScript console
```

## Tests

```sh
go test ./...            # domain, ledger, priority, provider, scheduler, store, app, api
go test -race ./internal/app ./internal/ledger ./internal/scheduler
cd web && npm test       # formatters, dictionary parity, submission reducer
cd web && npx tsc --noEmit && npm run build
```

## Known limits (intentional)

- Jobs, wallets and sessions are in memory; restarting the daemon keeps accounts but resets
  projects/jobs (workspaces are recreated with their starting grant).
- OAuth verifies Google identity only; the runtime adapter remains the deterministic simulator.
  A real Colab Runtime adapter can consume the stored refresh token later.
- Connected Colab accounts, notebooks, shared-folder grants and the proxy pool live in memory;
  restarting the daemon resets them. Authenticated CLI kernel sessions are terminated on shutdown.
- Shared folders read files from the backend host. `provider=gdrive` means a Drive directory mounted
  there; direct Google Drive API browsing is not implemented. Only root-level files are importable.
- The admin-selected CoShareLAB GDrive root and its per-user allocations live in memory; the
  directories themselves persist on the mounted drive.
- GDrive mounting requires rclone and macFUSE (macOS) or fuse3 (Linux) on the backend host. The mount
  panel surfaces install/remote/mount errors instead of hiding them.
- Notebook files are limited to 1 MB at upload; cell outputs are stored as text (no rich display data).
- A notebook kernel is a real Colab session and consumes real credits; stopping releases the VM.
- Tokens are in-memory only, so restarting the daemon signs every browser out.
- Object storage, NATS/Postgres, Prometheus and an external watchdog are ports, not deployments.
- Off-peak scheduling windows, reservations, true dual-GPU migration and admin force-stop are not
  wired yet; the flags and event vocabulary exist so they can be added without schema changes.
- Every user-created project receives the 100-credit onboarding grant and there is no per-user
  project cap yet; treat those credits as demo points, not a billing boundary. The project daily
  limit is also checked at submission time and does not count outstanding holds or notebook starts.
- Public projects are readable and usable by every signed-in user. Private projects stay hidden from
  other users **and platform admins**; the owner manages collaborators explicitly.
- Admin credit adjustments target the user's personal workspace wallet. Projects created by a user
  keep separate wallets (each starts with 100 onboarding credits). Project deletion removes its jobs but keeps
  ledger entries for audit.
- Simulation advances 30 s of runtime per 900 ms tick; production would reconcile real clocks.
- Notebook concurrency is not yet included in a project's `ConcurrencyLimit`; job concurrency is.
- Bearer tokens live in browser `localStorage`; serve the console over HTTPS and keep the
  dependency tree patched for XSS defense in depth.

`design.md` is the source product brief and is intentionally untracked.
