package services

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"sync"
	"time"

	"golang.org/x/image/draw"
)

const (
	maxFrameEdge = 1280
	frameQuality = 80
)

var ErrNoFrame = errors.New("no screen frame available")

// FrameServices holds a single pending frame and runs at most one encoder.
// Capture replaces the pending frame without waiting for a consumer.
type FrameServices struct {
	mu      sync.Mutex
	latest  *Frame
	cached  *ProcessedFrame
	active  *frameJob
	changed chan struct{}
	stopped chan struct{}
	status  FrameStatus

	// Only the active encoder touches scratch. No response references it.
	scratch *image.RGBA
}

type FrameStatus struct {
	Running      bool    `json:"running"`
	Received     uint64  `json:"received"`
	Processed    uint64  `json:"processed"`
	Dropped      uint64  `json:"dropped"`
	Failed       uint64  `json:"failed"`
	Pending      bool    `json:"pending"`
	Processing   bool    `json:"processing"`
	LatestID     uint64  `json:"latest_id"`
	ProcessedID  uint64  `json:"processed_id"`
	Width        int     `json:"width"`
	Height       int     `json:"height"`
	JPEGBytes    int     `json:"jpeg_bytes"`
	ProcessingMS float64 `json:"processing_ms"`
}

// ProcessedFrame is read-only. Source dimensions allow model coordinates to
// be mapped back to the screen even if the display has since changed.
type ProcessedFrame struct {
	ID           uint64
	Timestamp    time.Time
	SourceWidth  int
	SourceHeight int
	Width        int
	Height       int
	JPEG         []byte
}

type frameJob struct {
	id     uint64
	done   chan struct{}
	result *ProcessedFrame
	err    error
}

func (f *FrameServices) publish(frame *Frame) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.latest == nil {
		f.stopped = make(chan struct{})
		f.status.Running = true
	}
	if f.status.Pending {
		f.status.Dropped++
	}
	f.latest = frame
	f.cached = nil
	f.status.Received++
	f.status.Pending = true
	f.status.LatestID = frame.ID
	if f.changed != nil {
		close(f.changed)
		f.changed = nil
	}
}

// clear wakes blocked readers and waits for any in-flight encode to release
// its pixels. A reader from this session cannot pick up a later session's frame.
func (f *FrameServices) clear() {
	f.mu.Lock()
	if f.stopped != nil {
		close(f.stopped)
	}
	job := f.active
	f.latest, f.cached, f.active = nil, nil, nil
	f.changed, f.stopped = nil, nil
	f.status = FrameStatus{}
	f.mu.Unlock()
	if job != nil {
		<-job.done
	}
	f.scratch = nil
}

func (f *FrameServices) latestFrame() *Frame {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.latest
}

func (f *FrameServices) GetFrameStatusService() FrameStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

// GetProcessedFrameService returns nil, nil if the caller has seen the newest ID.
func (f *FrameServices) GetProcessedFrameService(ctx context.Context, after uint64) (*ProcessedFrame, error) {
	return f.next(ctx, after, false)
}

// WaitForFrameService lets an inference loop sleep until a newer image exists.
// Ask again only after finishing inference to skip all intermediate images.
func (f *FrameServices) WaitForFrameService(ctx context.Context, after uint64) (*ProcessedFrame, error) {
	return f.next(ctx, after, true)
}

func (f *FrameServices) next(ctx context.Context, after uint64, wait bool) (*ProcessedFrame, error) {
	f.mu.Lock()
	stopped := f.stopped
	for {
		if err := ctx.Err(); err != nil {
			f.mu.Unlock()
			return nil, err
		}
		if f.latest == nil || stopped != f.stopped {
			f.mu.Unlock()
			return nil, ErrNoFrame
		}
		var wake chan struct{}
		var requested *frameJob
		switch {
		case f.latest.ID <= after:
			if !wait {
				f.mu.Unlock()
				return nil, nil
			}
			if f.changed == nil {
				f.changed = make(chan struct{})
			}
			wake = f.changed
		case f.cached != nil:
			frame := f.cached
			f.mu.Unlock()
			return frame, nil
		default:
			if f.active == nil {
				job := f.claimLatest()
				go f.process(job, f.latest)
			}
			// Share work for this frame. If an older encode is busy, select
			// the newest raw frame only once that encoder becomes available.
			if f.active.id == f.latest.ID {
				requested = f.active
			}
			wake = f.active.done
		}
		f.mu.Unlock()

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-stopped:
			return nil, ErrNoFrame
		case <-wake:
		}
		if requested != nil {
			return requested.result, requested.err
		}
		f.mu.Lock()
	}
}

// claimLatest reserves the encoder for the current frame while f.mu is held.
func (f *FrameServices) claimLatest() *frameJob {
	f.active = &frameJob{id: f.latest.ID, done: make(chan struct{})}
	f.status.Pending = false
	f.status.Processing = true
	return f.active
}

func (f *FrameServices) process(job *frameJob, frame *Frame) {
	start := time.Now()
	result, err := f.prepareFrame(frame)
	elapsed := time.Since(start)

	f.mu.Lock()
	defer f.mu.Unlock()
	defer close(job.done)
	if f.active != job {
		job.err = ErrNoFrame
		return
	}
	f.active = nil
	f.status.Processing = false
	job.result, job.err = result, err
	if err != nil {
		f.status.Failed++
		return
	}
	if f.latest == frame {
		f.cached = result
	}
	f.status.Processed++
	f.status.ProcessedID = result.ID
	f.status.Width, f.status.Height = result.Width, result.Height
	f.status.JPEGBytes = len(result.JPEG)
	f.status.ProcessingMS = float64(elapsed.Microseconds()) / 1000
}

func (f *FrameServices) prepareFrame(frame *Frame) (*ProcessedFrame, error) {
	img := frame.pixels
	width, height := img.Rect.Dx(), img.Rect.Dy()
	if edge := max(width, height); edge > maxFrameEdge {
		// Round to the nearest pixel and keep very narrow screens non-empty.
		w := max(1, (width*maxFrameEdge+edge/2)/edge)
		h := max(1, (height*maxFrameEdge+edge/2)/edge)
		bounds := image.Rect(0, 0, w, h)
		if f.scratch == nil || f.scratch.Rect != bounds {
			f.scratch = image.NewRGBA(bounds)
		}
		draw.ApproxBiLinear.Scale(f.scratch, bounds, img, img.Rect, draw.Src, nil)
		img = f.scratch
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: frameQuality}); err != nil {
		return nil, err
	}
	return &ProcessedFrame{
		ID: frame.ID, Timestamp: frame.Timestamp,
		SourceWidth: width, SourceHeight: height,
		Width: img.Rect.Dx(), Height: img.Rect.Dy(),
		JPEG: buf.Bytes(),
	}, nil
}
