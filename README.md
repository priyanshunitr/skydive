# SkyDive

SkyDive's Go and Gin backend manages an agent session and a separate screen
capture worker. The agent endpoints record the selected mode. Capture starts
only on an explicit `POST /screen/start`. Audio, inference and desktop actions
are still to come. Restarting the server clears both sessions.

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

## Screen capture

The capture worker reads the primary display. It keeps the latest distinct
frame in memory and encodes it as a JPEG on the first request for that frame.
Slow clients skip intermediate frames. The server does not write screenshots
to disk or send them to an external service.

| Method | Path | Behavior |
| --- | --- | --- |
| POST | `/screen/start` | Starts capture and waits for the first frame. Returns 409 if active or 503 if capture fails. |
| GET | `/screen/status` | Returns the active backend, dimensions, frame counts, timing and any capture error. |
| GET | `/screen/latest` | Returns `image/jpeg` with `X-Frame-ID` and `X-Captured-At`, or 404 without a frame. |
| POST | `/screen/stop` | Waits for the worker to finish and drops the cached frame. Safe to repeat. |

Use `127.0.0.1:8000` or `localhost:8000`. Other local programs can read the
frame while capture is active. Stop it with `/screen/stop` when finished.
The agent start and stop routes do not change screen capture.

This PowerShell example captures for a few seconds and checks the JPEG size
without saving a file. It stops capture even if the check fails.

```powershell
$screen = 'http://127.0.0.1:8000/screen'
$session = Invoke-RestMethod -Method Post -Uri "$screen/start" -ErrorAction Stop
try {
    Start-Sleep -Seconds 3
    (Invoke-RestMethod -Uri "$screen/status").data
    (Invoke-WebRequest -Uri "$screen/latest").RawContentLength
} finally {
    Invoke-RestMethod -Method Post -Uri "$screen/stop"
}
```

### Reading the metrics

SkyDive targets 30 checks per second. On 64-bit x86 Windows it tries DXGI
desktop duplication first. If that cannot supply an initial frame it falls
back to `kbinani/screenshot`. The fallback is also used on other platforms.

- `poll_fps` measures checks per second. `fps` counts acquired images per
  second. Both are session averages after the first frame. DXGI can return
  no update when the desktop is idle, so `fps` can be lower than `poll_fps`.
- `capture_ms` measures the last successful acquisition, excluding pixel
  comparison and JPEG encoding.
- `frames_captured` counts acquired images. `frames_changed` counts the first
  frame and subsequent pixel or dimension changes. Only a change advances
  `frame_id` and the timestamp on the JPEG. IDs increase across restarts of
  capture within the same server process.
- If the display becomes unavailable, the worker stops, releases the cached
  frame and reports `last_error`. Start a new session once the display is ready.

## Frame processing and backpressure

Use these routes during the same `/screen/start` session. Reading a frame
does not start capture. The original `/screen/latest` still returns the
full-resolution JPEG.

| Method | Path | Behavior |
| --- | --- | --- |
| GET | `/frames/latest` | Returns a JPEG at quality 80 with a maximum long edge of 1280 pixels. Preserves aspect ratio and never enlarges small images. |
| GET | `/frames/latest?after=15` | Returns a frame with ID greater than 15, or HTTP 204 with no body if nothing has changed. |
| GET | `/frames/status` | Returns processing counters, output size and last processing time. |

An invalid `after` value returns 400. Without an active frame, either image
request returns 404. Both image routes share the same frame IDs and capture
timestamps. Processed responses also carry `X-Source-Width`, `X-Source-Height`,
`X-Frame-Width` and `X-Frame-Height` so a consumer can scale coordinates back
to the source display.

### How to consume frames

Read a frame when ready for work. After processing it, pass the previous
`X-Frame-ID` as `after` on the next request. Inside Go, a worker can call
`screenService.Frames.WaitForFrameService(ctx, lastID)` to sleep until a newer
frame is available. Canceling the context or stopping capture wakes the worker.

Capture keeps one pending image. If a newer image arrives before the encoder
claims it, the older image is dropped. At most one encode runs at a time.
Readers of the same frame share its result. A reader waiting behind an older
encode takes the newest available frame when the encoder is free. An image
already being encoded retains its original ID and timestamp.

- `received` counts distinct images from capture. `dropped` counts images
  replaced before processing, including when there are no consumers.
- `processed` counts successful encodes. Cached reads do not increase it.
  `pending` and `processing` indicate whether an image is waiting or being encoded.
- `latest_id` and `processed_id` identify the newest input and last successful
  output. `processing_ms` measures resizing and JPEG encoding. `jpeg_bytes`
  gives the resulting payload size. Stopping capture clears these metrics.

See [the frame benchmarks](BENCHMARKS.md) for the 30 FPS producer test and a
reproducible comparison of the two JPEG paths.

## Backend structure

- `main.go` creates the Gin router, wires each service into its controller and starts the server.
- `controllers/agent.go` registers the route group, validates input and returns JSON.
- `services/agent.go` owns session state and synchronizes concurrent access.
- `controllers/screen.go` registers the screen routes and serves status and JPEG responses.
- `services/screen.go` manages capture, change detection and the latest frame.
- `services/screen_windows.go` handles DXGI setup and cleanup on Windows amd64.
- `controllers/frame.go` serves processed images and processing metrics.
- `services/frame.go` selects the newest frame, resizes it and shares the encoded result.

## Checks

Automated tests use generated images and do not access the desktop.

```sh
go test ./...
go vet ./...
```
