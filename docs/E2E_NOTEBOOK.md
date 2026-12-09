# Notebook + shared-folder end-to-end test — 2026-12-10

## Setup

- CLI authenticated with `google-colab-cli 0.8.1` (`--auth oauth2`)
- Shared folder: `/tmp/coshare-shared`, registered as admin-owned, `provider=local`
  (the `gdrive` provider is the same mounted-directory contract)
- File: `shared.txt` containing `shared data from main account`
- Subaccount `lin`, private project `proj_lin`
- Notebook GPU: T4, max runtime 10 min, credit cap 2

## Permission check before notebook run

| Actor | Shared folders visible | Files visible | Notebook access |
|---|---:|---:|---:|
| lin (ACL read granted) | 1 | `shared.txt` | allowed |
| mei (before ACL grant) | 0 | — | — |
| mei (after admin grant) | 1 | `shared.txt` | — |
| mei (after admin revoke) | 0 | — | — |
| mei on lin's private notebook | — | — | **403** |

Admin grant/revoke used:

```http
PUT /v1/admin/shared/folders/shr_e950cf3ada57138e/acl
{"username":"mei","permission":"read"}   # then "" to revoke
```

## Notebook run

```http
POST /v1/notebooks                         → nb_1aa22d5870f8f472
PUT  /v1/notebooks/<id>                     → maxRuntime=10, maxCredits=2
POST /v1/notebooks/<id>/start               → state=running, hold=1.8
POST /v1/notebooks/<id>/import              → /content/shared.txt
POST /v1/notebooks/<id>/cells/0/run         → "GPU: Tesla T4"
POST /v1/notebooks/<id>/cells/1/run         → "shared data from main account"
POST /v1/notebooks/<id>/stop                → state=stopped
```

Observed results:

```text
kernel start: 7.86 s (HTTP 200)
cell 1 run:   7.60 s → GPU: Tesla T4
cell 2 run:   8.86 s → shared data from main account
imported:     ['/content/shared.txt']
notebook spend at stop: 0.238 credits
wallet:       granted=100.000 available=99.762 reserved=0 spent=0.238
```

The shared file read inside the T4 kernel proves the ACL import path actually
uploaded the file, not just recorded metadata.

## Session cleanup issue found and fixed

The first `stop` response reported `state=stopped` but the T4 session
`nb-1aa22d58` was still visible in `colab sessions`; the stop error had been
discarded. The session was terminated manually, then the implementation was
corrected:

- `colabcli.StopSession` retries up to three times and returns the last error.
- `notebook.Stop` now returns an error and keeps the running state/hold if the
  remote stop fails, instead of claiming success.
- `notebook.Delete` refuses to delete while the remote stop fails.
- Automatic limit stops retry on the next tick and keep the error visible.

Final verification after manual cleanup:

```text
[colab] No active sessions found on server.
Current balance: 2499.81 compute units
Usage rate: 0.00/hr
Active assignments: 0
```

## Guarantees covered by automated tests

- `internal/shared/shared_test.go` — ACL grants/revoke, path traversal and
  symlink escape rejection, folder deletion.
- `internal/notebook/notebook_test.go` — hold on start, minute billing,
  cell output, import ACL, stop releases hold, budget rejection.
- `internal/api/server_test.go` — notebook CRUD/start/run/import permissions and
  cross-project 403, shared-folder admin ACL endpoints.
- `web/src/notebookFiles.test.ts` — `.ipynb` upload parsing.

## Boundary

Notebook kernels are real Colab sessions via the official CLI. Shared files are
read from a directory on the backend host; `provider=gdrive` expects the Drive
folder to be mounted there. Direct Google Drive API access is not implemented.
Notebooks and shared-folder grants live in memory and reset on restart.
