# Hualong Patrol Server

A production-grade Go backend for the Hualong Protection Station patrol scheduling
and emergency equipment dispatch system. It coordinates patrol captains, forest
rangers, warehouse keepers and station masters through a JSON HTTP API.

## Purpose

- **Captains** generate patrol task orders scoped by fire-prevention grid, fire
  season level and crew size.
- **Rangers** draw walkie-talkies, GPS locators and emergency packs from the
  warehouse, report their position every 30 minutes, and file fire / poaching /
  wildlife anomaly reports.
- **Warehouse keepers** register and restock gear; the system auto-freezes issue
  when stock drops below the safety threshold.
- **Station masters** receive escalated Level-1 anomaly reports that are not
  acknowledged within 15 minutes.

### Enforced business rules

| Rule | Mechanism |
|---|---|
| One patrol group per grid per time slot | Atomic grid exclusivity check in the store |
| Previous walkie-talkie must be returned before re-issue | `HasUnreturnedEquipment` guard |
| Level-1 anomaly > 15 min → auto-escalate | Background escalation job |
| Patrol < 4 h → invalid attendance | `Attendance.Finalize` validation |
| Inventory below safety threshold → freeze + notify | Store freeze check in `TryLockItems` |
| Concurrent last-item claim → submission-time winner | Steal-by-submission-time logic |
| Mid-submission disconnect → rollback lock | Two-phase lock + rollback job |
| Track upload failure → local cache + replay | `TrackingService` cache buffer |
| Equipment ledger, attendance & tracks always consistent | Single-mutex atomic store |

## Quick start

```bash
go run ./cmd/server          # listens on :54245
```

Environment variables:

| Variable | Default | Description |
|---|---|---|
| `PATROL_HTTP_ADDR` | `:54245` | Listen address |
| `PATROL_ESCALATION_INTERVAL` | `30s` | How often the escalation job runs |
| `PATROL_ROLLBACK_TIMEOUT` | `2m` | Max time an issue may stay Locked before auto-rollback |

## Main HTTP API

| Method | Path | Description |
|---|---|---|
| `POST` | `/api/tasks` | Create patrol task order |
| `GET` | `/api/tasks` | List tasks |
| `GET` | `/api/tasks/{id}` | Get task + attendance |
| `POST` | `/api/tasks/{id}/activate` | Depart with crew |
| `POST` | `/api/tasks/{id}/complete` | Return and validate attendance |
| `POST` | `/api/tasks/{id}/cancel` | Cancel draft/assigned task |
| `POST` | `/api/equipment` | Register gear |
| `GET` | `/api/equipment` | List gear |
| `GET` | `/api/equipment/inventory` | Stock snapshot + freeze status |
| `POST` | `/api/issues` | Submit equipment issue (idempotent) |
| `GET` | `/api/issues` | List issues |
| `GET` | `/api/issues/{id}` | Get issue |
| `POST` | `/api/issues/{id}/confirm` | Confirm locked issue |
| `POST` | `/api/issues/{id}/rollback` | Rollback (disconnect recovery) |
| `POST` | `/api/issues/{id}/return` | Return gear |
| `POST` | `/api/tracks` | Upload GPS track point |
| `GET` | `/api/tracks/{taskId}` | Get track history |
| `POST` | `/api/tracks/replay` | Replay cached tracks |
| `POST` | `/api/anomalies` | Report anomaly |
| `GET` | `/api/anomalies` | List anomalies |
| `POST` | `/api/anomalies/{id}/acknowledge` | Acknowledge |
| `POST` | `/api/anomalies/{id}/resolve` | Resolve |
| `GET` | `/api/notifications` | List system notifications |
| `GET` | `/api/health` | Health check |

## Tests

```bash
go test -timeout=120s -count=1 ./...
go test -race ./...            # race detector for concurrency tests
```

## Docker

```bash
docker build -t patrol-server .
docker run -p 54245:54245 patrol-server
```

Multi-arch build (amd64 + arm64):

```bash
docker buildx build --platform linux/amd64,linux/arm64 -t patrol-server .
```

The Dockerfile uses a pinned `golang:1.26` build stage and a minimal
`alpine:3.21` runtime stage containing only the static binary. The final image
exposes port 54245.
