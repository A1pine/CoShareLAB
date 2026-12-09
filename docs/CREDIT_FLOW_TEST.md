# Credit allocation / subaccount spend / admin withdrawal — verified

Deterministic integration test:
`internal/app/credits_test.go :: TestCreditAllocationUsageAndWithdrawal`

Scenario:

1. A subaccount (`lin`) owns a personal workspace, created with 100 onboarding credits.
2. Admin allocates **+50** credits.
3. The subaccount submits a job against that workspace; the job reserves 10 credits.
4. The job runs to success and settles actual usage.
5. Admin withdraws 20 available credits.
6. A second job reserves credits; admin withdrawal must not touch reserved credits.
7. Overdraw beyond available is rejected.
8. Cancelling the second job refunds its full reservation.
9. The append-only ledger must reconcile and contain `GRANT`, `HOLD`, `CAPTURE`, `RELEASE`, `DEBIT`.

Actual test output:

```text
=== RUN   TestCreditAllocationUsageAndWithdrawal
    credits_test.go:27: after allocation: granted=150.00 available=150.00
    credits_test.go:41: after submit: reserved=10.00 available=140.00
    credits_test.go:57: after success: spent=3.37 available=146.63 reserved=0.00
    credits_test.go:73: after admin withdrawal -20: granted=130.00 available=126.63 spent=3.37
--- PASS: TestCreditAllocationUsageAndWithdrawal (0.00s)
PASS
```

Invariant checked after every step:

```
available + reserved + spent == granted
126.63    + 0.00     + 3.37  = 130.00
```

Additional assertions:

- The 10-credit reservation is protected from withdrawal.
- `AdjustCredits(-10000)` returns `credit_insufficient`.
- Cancelling the second job releases its hold (`reserved == 0`).
- `ledger.Reconcile()` passes at the end.

## Scope note

Admin allocation targets the user's **personal workspace wallet**. Projects created by a user have
independent wallets (each currently seeded with 100 onboarding credits). A future unified user
balance would change this model; it is not what the current implementation does.

The real T4 run in `docs/E2E_REAL_GPU.md` used the admin smoke path and did not consume platform
credits, so this test is the authoritative check for allocation/usage/withdrawal settlement.
