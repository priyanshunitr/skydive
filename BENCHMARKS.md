# SkyDive frame benchmarks

These tests use generated pixels. They cover frame selection, resizing and JPEG
encoding. Desktop capture, network transfer, model inference and action latency
are outside these measurements.

## A 30 FPS source and a 2 FPS reader

The test uses Go's virtual clock and SkyDive's capture loop. Each tick supplies
a distinct image. The reader asks for a frame every 500 ms, starting 499 ms
after the first capture. This timing keeps each read just before a producer tick.

| Measurement | Result |
| --- | ---: |
| Frames received | 300 |
| Frames processed | 20 |
| Frames dropped before encoding | 280 |
| Pending frames at the end | 0 |
| Delivered frame IDs | 15, 30, 45, …, 300 |

Every read selected the most recent frame, less than one capture interval old
on the simulated clock. A separate test holds the encoder on frame 1 while
frames 2 through 30 arrive. The next encode takes frame 30 and skips 28 frames.

```sh
go test -v ./services -run 'TestFrameBackpressure30To2|TestBusyEncoderTakesNewestPendingFrame'
```

## JPEG preparation from a 4K input

Measured on Windows amd64 with Go 1.26.5 and an AMD Ryzen 7 7735HS. The
benchmark uses the same generated 3840 × 2160 image of gradients and lines
for each operation. It bypasses the JPEG result caches. The processed path
reuses its resize buffer. Times are medians of three benchmark runs.

| Output | Time per operation | JPEG bytes | Allocated bytes per operation |
| --- | ---: | ---: | ---: |
| 3840 × 2160, quality 85 | 84.65 ms | 661,972 | 2,097,744 |
| 1280 × 720, quality 80 | 26.44 ms | 155,490 | 608,663 |

On this input, resizing and encoding took 68.8% less time and produced a
76.5% smaller JPEG. The settings trade fine detail for speed. Small text may
need the full-resolution endpoint. Timing and compression depend on the
machine and image content.

```sh
go test ./services -run '^$' -bench '^BenchmarkFrame4K$' -count=3 -benchmem -benchtime=1s
```
