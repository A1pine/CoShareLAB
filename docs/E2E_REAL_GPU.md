# Real GPU end-to-end test — 2026-12-10

## Scope

Admin-triggered real-runtime smoke test through the CoShareLAB API:

```
POST /v1/admin/colab/smoke  {"gpu":"T4"}
```

The backend invoked the authenticated official CLI as:

```
colab --auth oauth2 run --gpu T4 --timeout 300 scripts/mnist_t4_smoke.py
```

`colab run` provisions a fresh VM, executes the script and releases the VM on
exit. The script trains a small CNN on 2,048 MNIST samples and evaluates on 512.

## Environment

| Item | Value |
|---|---|
| CLI | google-colab-cli 0.8.1 |
| Auth | `oauth2` (CLI keyring token) |
| Requested GPU | T4 |
| Actual GPU | Tesla T4 |
| PyTorch / CUDA | 2.14.1+cu130 / 13.0 |
| Compute balance before | 2499.88 CU |
| Compute balance after | 2499.88 CU (billing may settle later) |
| Active sessions after | none |

## Result

```json
{
  "success": true,
  "gpu": "T4",
  "durationSeconds": 29.03,
  "result": {
    "gpu": "Tesla T4",
    "device": "cuda",
    "train_samples": 2048,
    "test_samples": 512,
    "epochs": 1,
    "train_loss": 1.5005,
    "test_accuracy": 0.7793,
    "seconds": 2.42,
    "torch": "2.14.1+cu130",
    "cuda": "13.0"
  }
}
```

Selected output:

```
COSHARE_START mnist_t4_smoke
COSHARE_DATA ready gpu=Tesla T4
COSHARE_TRAIN begin samples=2048
COSHARE_TRAIN done loss=1.5005
COSHARE_EVAL begin samples=512
COSHARE_RESULT {"gpu": "Tesla T4", ..., "test_accuracy": 0.7793, "seconds": 2.42}
[colab] Stopping session 'run-3d959d'...
[colab] Session terminated.
```

Wall-clock from API request to response: **36.65 s** (including provisioning,
dataset download, training, evaluation and teardown).

The user's earlier CPU session `3840be` was stopped before the test:

```
[colab] Session terminated.
[colab] No active sessions found on server.
```

## Boundary

This validates the real Colab CLI identity, T4 allocation, remote execution,
result parsing and automatic teardown. The job scheduler/provider adapter still
uses the simulated runtime for normal jobs; wiring this CLI path into
`provider.Adapter` (acquire / exec / checkpoint / stop) is the next step.
