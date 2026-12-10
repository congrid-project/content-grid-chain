# verifierd (off-chain) — chain-driven publisher verification

`verifierd` is an off-chain agent that delivers the chain-required drand round, **polls the chain for assignments**, waits until scheduled start time, verifies content, and submits results on-chain via commit–reveal. The standalone `drand-relayer` has been removed.

## What it does

- **Delivers required drand randomness** by querying `DrandRequirement` and fetching only the exact unfilled round.
- **Polls assignments** using registry query `VerifierAssignments` for its verifier address.
  - New publisher registrations are queued for the **next round** (not verified immediately in the current round).
- **Validates assignment determinism locally** (round seed + domain => expected start time) before submitting tx.
  - Seed source is anchored by chain metadata (`chain_id`, `round_start`, `anchor_height`, `anchor_hash`).
  - `RoundMeta` also exposes `verifier_set_hash` / `verifier_set_size` for auditability of assignment inputs.
- **Waits until startAt** for each assignment (assignment schedule is fully determined on-chain).
- **Verifies homepage** and marks **pass** if:
  - page is reachable (HTTP 2xx/3xx), and
  - homepage contains a **Congrid member badge**:
    - `<a href="https://congrid.net" rel="nofollow">` (or `https://www.congrid.net/`) with no query/fragment. `rel="nofollow"` is an HTML output convention, not a verification requirement; it is not checked on-chain or by verifierd.
    - the `<a>` wraps an `<img>`
    - `<img src>` is served from `https://congrid.net/...` and includes `publisher=<domain>` and `wallet=<verification_owner>`
    - `verification_owner` is the current owner in a normal round and the candidate owner in a re-registration round. It must exactly match the wallet snapshot in the assignment.
- Lease and similar-site links do not change publisher activity. Similar-site links affect only the reward multiplier.
- **Submits commit** via `content-grid-d verifier commit ...`.
- **Waits for reveal window**, then **reveals** via `content-grid-d verifier reveal ...`.

> Assignment cadence is controlled by on-chain params (`round_interval_seconds`, `assignment_delay_max_seconds`, `submission_window_seconds`, `commit_window_seconds`).
> - With hourly rounds (`round_interval_seconds >= 3600`), assignment start times use deterministic **minute slots (0–59)** inside the round.
> - With short/faster rounds (dev/e2e), start times use deterministic second offsets constrained by `assignment_delay_max_seconds`.

## Config

Copy and edit:

```bash
cp offchain/verifierd/config.example.json offchain/verifierd/config.json
```

Fields:
- `grpc_addr`: chain gRPC endpoint (default `127.0.0.1:9090`)
- `listen_addr`: health/readiness HTTP endpoint (default `127.0.0.1:9200`)
- `verifier_address`: verifier bech32 (`congrid1...`)
- `state_dir`: pending commit/reveal state directory used to persist nonces across tx timeouts and process restarts
- `poll_interval_seconds`: assignment poll interval
- `verify_scheme`: `https` (default) or `http` for local dev
- `commit_start_buffer_seconds`: delay after assignment start before submitting commit, avoiding block-time edge cases
- `commit_window_seconds`: local commit window used by verifierd scheduling (must be aligned with on-chain params)
- `round_interval_seconds`: expected round interval for deterministic assignment validation (default `3600`)
- `assignment_delay_max_seconds`: expected assignment delay cap used in deterministic validation (default `round_interval_seconds`)
- `disable_assignment_check`: set `true` to bypass verifierd's local deterministic assignment validation (default `false`)
- `retry_backoff_seconds`: backoff after retriable commit/reveal errors such as sequence mismatch, reveal window not open, or tx wait timeout
- `tx_inclusion_timeout_seconds`: how long to wait for submitted tx inclusion and successful tx `code`
- `drand`: embedded delivery settings (`disabled`, `api_base_url`, `request_timeout_seconds`, deterministic fallback controls `relay_stagger_seconds` / `relay_max_delay_seconds`, and optional message-specific `fee_granter`)
- `submit`: tx submission settings for `content-grid-d`
  - `binary`
  - `node`, `from`, `keyring_backend`, `keyring_dir`, `keyring_passphrase_env`, `home`
  - `gas`, `gas_adjustment`, `fees`, `gas_prices`, `fee_granter`, `broadcast_mode`, `yes`

For production, use `gas=250000`, empty `fees`, and
`gas_prices=0.001ucongrid`. This pays approximately `250ucongrid/tx` at the
documented validator minimum instead of a fixed `5000ucongrid/tx`. Increase the
gas price if validators enforce a higher minimum. `fees` and `gas_prices` are
mutually exclusive.

See `docs/drand.md` for the exact-round mapping, strict on-chain validation, and feegrant guidance.
See [`verifierd-node-integration.md`](verifierd-node-integration.md) for the
node-process integration assessment.

For unattended container deployments with `keyring_backend=file`, set `submit.keyring_passphrase_env` to the name of an environment variable that holds the passphrase.

## Run

For Windows binaries, the offline installer and the native status/control GUI,
see [Windows Verifier](verifier-windows.md).

One immediate poll (and wait for any started assignment windows):

```bash
go run ./offchain/verifierd --config offchain/verifierd/config.json --once
```

Long-running agent:

```bash
go run ./offchain/verifierd --config offchain/verifierd/config.json
```

## Health and readiness

Long-running mode exposes:

- `GET /healthz` on `listen_addr`: liveness only, returns `200 ok` while the process can serve HTTP.
- `GET /readyz` on `listen_addr`: readiness JSON, returns `200` after successful chain polling and `503` when polling has never succeeded, the last poll failed, or the last successful poll is stale.

Example:

```bash
curl -fsS http://127.0.0.1:9200/healthz
curl -s http://127.0.0.1:9200/readyz | jq .
```

The readiness body includes operator-facing state such as `last_poll_error`, `consecutive_errors`, `last_scan_assignments`, `in_flight_assignments`, `pending_reveals`, the latest assignment worker error, and `drand_*` requirement/submission fields. `drand_relay_rank`, `drand_relay_total`, and `drand_relay_not_before_unix` distinguish an intentional fallback wait from a delivery failure.
