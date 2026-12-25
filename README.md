# SkyDive

SkyDive's Go and Gin backend manages one in-memory agent session. Starting a
session records the selected mode. Screen capture, audio, inference and desktop
actions are still to come. Restarting the server clears the session.

## Run locally

With Go 1.25 or newer, run the following from the repository root.

```sh
go run .
```

Open [the health check](http://127.0.0.1:8000/ping) to verify the server.
It listens on the local machine only. Press Ctrl+C to stop it.

## API

| Method | Path | Behavior |
| --- | --- | --- |
| GET | `/ping` | Returns `{"message":"pong from gin"}`. |
| GET | `/agent/status` | Returns the current session state. |
| POST | `/agent/start` | Accepts `{"mode":"concurrent"}` or `{"mode":"sequential"}`. |
| POST | `/agent/stop` | Clears the session. Repeated calls are safe. |

An invalid start request returns HTTP 400. Starting while a session is active
returns HTTP 409 and leaves the active mode unchanged. Stop the session before
switching modes.

Try the session endpoints in a second PowerShell terminal.

```powershell
$base = 'http://127.0.0.1:8000'
Invoke-RestMethod -Method Post -Uri "$base/agent/start" -ContentType 'application/json' -Body '{"mode":"concurrent"}'
Invoke-RestMethod -Uri "$base/agent/status"
Invoke-RestMethod -Method Post -Uri "$base/agent/stop"
```

## Backend structure

- `main.go` creates the Gin router, wires the service into the controller and starts the server.
- `controllers/agent.go` registers the route group, validates input and returns JSON.
- `services/agent.go` owns session state and synchronizes concurrent access.

## Checks

```sh
go test ./...
go vet ./...
```
