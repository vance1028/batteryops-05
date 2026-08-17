# batteryops

Energy-storage battery cabin inspection and repair operations service.

`batteryops` is a single Go service that coordinates the daily inspection of
battery cabins, the escalation of abnormal readings into maintenance work
orders, the dual-confirmation grid switching workflow, and a spare-parts
inventory ledger. State is held in a thread-safe in-memory store; all mutating
workflows run inside a single transaction so reads and writes are consistent.

## Requirements

- **Go 1.26** (the module targets `go 1.26`).
- Docker (optional, for containerised builds).

## Architecture

```
cmd/server/main.go        # entry point: seeds data, serves HTTP on :54467
internal/domain/           # entities and rules (cabins, tasks, work orders, grid ops, parts)
internal/store/            # thread-safe in-memory persistence with transactions
internal/service/          # workflow orchestration (inspect -> report -> repair -> grid)
internal/httpapi/          # HTTP handlers, idempotency cache, status mapping
```

The dependency direction is `domain <- store <- service <- httpapi <- cmd`,
keeping business logic free of I/O concerns. `service.Clock` abstracts time so
SLA logic is deterministic in tests.

## Running locally

```bash
go run ./cmd/server
```

The server listens on **port 54467** by default. Override it with `PORT`:

```bash
PORT=8080 go run ./cmd/server
```

Health check:

```bash
curl http://localhost:54467/health
```

## Docker

The `Dockerfile` is a multi-stage build using `golang:1.26-alpine` and a
slim `alpine` runtime. It builds `./cmd/server` into a static binary and
exposes **54467**.

```bash
docker build -t batteryops .
docker run --rm -p 54467:54467 batteryops
```

The container runs as a non-root `app` user and defaults `PORT=54467`.

## API

All request/response bodies are JSON. Mutating endpoints honour an
`Idempotency-Key` header: a repeated request with the same key (scoped to method
and path) replays the original response instead of re-executing the operation.

| Method | Path | Description |
| --- | --- | --- |
| GET | `/health` | Liveness probe. |
| GET | `/api/cabins` | List battery cabins. |
| GET | `/api/parts` | List spare parts and stock. |
| POST | `/api/parts/{sku}/restock` | Replenish a part (`{"qty":N}`). |
| GET | `/api/violations` | List recorded SLA violations. |
| POST | `/api/inspections` | Create an inspection (`{"cabin_id":"..."}`). |
| GET | `/api/inspections` | List inspections. |
| GET | `/api/inspections/{id}` | Get an inspection. |
| POST | `/api/inspections/claim` | Claim a task, reassigning to the adjacent cabin on conflict (`{"cabin_id","inspector_id"}`). |
| POST | `/api/inspections/{id}/start` | Move a claimed task into progress. |
| POST | `/api/inspections/{id}/readings` | Submit a reading (`{"temperature","voltage","soc"}`). |
| POST | `/api/inspections/{id}/report` | Escalate an abnormal reading to a work order (`{"description","black_start":bool}`). |
| POST | `/api/inspections/{id}/complete` | Complete a normal inspection. |
| GET | `/api/workorders` | List work orders. |
| GET | `/api/workorders/{id}` | Get a work order. |
| POST | `/api/workorders/{id}/dispatch` | Notify the shift leader (`{"leader_id"}`). |
| POST | `/api/workorders/{id}/accept` | Accept the order (`{"leader_id"}`). |
| POST | `/api/workorders/{id}/assign` | Assign a repair engineer (`{"engineer_id"}`). |
| POST | `/api/workorders/{id}/parts` | Requisition spare parts (`{"parts":[{"sku","qty"}]}`). |
| POST | `/api/workorders/{id}/complete` | Complete the repair; resumes suspended inspections. |
| GET | `/api/gridops` | List grid operations. |
| POST | `/api/gridops` | Initiate a grid operation (`{"type","cabin_id","initiated_by"}`). |
| POST | `/api/gridops/{id}/confirm` | Confirm from a duty station (`{"role":"dispatch|station","confirmer_id"}`). |
| POST | `/api/gridops/{id}/execute` | Execute after dual confirmation. |
| POST | `/api/gridops/{id}/abort` | Abort a not-yet-executed operation. |

## Key business rules

- **One inspector per cabin:** claiming a cabin already taken by another
  inspector reassigns the caller to the adjacent cabin.
- **Suspend during repair:** inspections triggered while a cabin is under repair
  are created in the suspended state and resumed when the repair completes.
- **Abnormal escalation:** a reading above 45 °C flags the task; the inspector
  must report it within 30 minutes or an SLA violation is recorded.
- **Black-start SLA:** black-start work orders carry a 2-hour response SLA.
- **Dual confirmation:** grid switches require confirmation from both the
  dispatch and station duty stations before execution.
- **Atomic inventory:** part requisition validates and deducts stock for all
  lines atomically; nothing is deducted if any line cannot be satisfied.
- **Dispatch retry:** failed shift-leader notifications are retried up to a
  configurable attempt limit by the background loop.

## Testing

```bash
go fmt ./...
go mod tidy
go mod verify
go build ./...
go test -timeout=120s -count=1 ./...
```

Tests cover the domain lifecycle rules, the service workflows (claim/reassign,
abnormal escalation, repair closed loop, grid dual-confirmation, SLA detection,
dispatch retry) and the HTTP layer (endpoint behaviour and idempotency).
