package services

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"math"
	"runtime"
	"sync"
	"time"
	"github.com/kbinani/screenshot"
)

const targetFPS = 30

var ErrCaptureRunning = errors.New("screen capture already running")
var errNoUpdate = errors.New("desktop unchanged")

type frameSource func() (*image.RGBA, error)

type ScreenServices struct {
	// Source can supply fresh, immutable images in tests. The default is display 0.
	Source frameSource

	// Serialize starts and stops without blocking status reads while waiting for the worker.
	lifecycle sync.Mutex
	cancel    context.CancelFunc
	done      chan struct{}

	mu     sync.RWMutex
	status ScreenStatus
	latest *Frame
	nextID uint64
}

type ScreenStatus struct {
	Running        bool      `json:"running"`
	Backend        string    `json:"backend,omitempty"`
	TargetFPS      int       `json:"target_fps"`
	Polls          uint64    `json:"polls"`
	PollFPS        float64   `json:"poll_fps"`
	FPS            float64   `json:"fps"`
	CaptureMS      float64   `json:"capture_ms"`
	FramesCaptured uint64    `json:"frames_captured"`
	FramesChanged  uint64    `json:"frames_changed"`
	FrameID        uint64    `json:"frame_id"`
	Width          int       `json:"width"`
	Height         int       `json:"height"`
	StartedAt      time.Time `json:"started_at,omitzero"`
	LastError      string    `json:"last_error,omitempty"`
}

// Frame is a read-only snapshot. A slow reader can finish encoding it while
// capture replaces the latest frame without queuing intermediate images.
type Frame struct {
	ID        uint64
	Timestamp time.Time
	pixels    *image.RGBA
	once      sync.Once
	encoded   []byte
	encodeErr error
}

func (f *Frame) JPEG() ([]byte, error) {
	f.once.Do(func() {
		var buf bytes.Buffer
		f.encodeErr = jpeg.Encode(&buf, f.pixels, &jpeg.Options{Quality: 85})
		f.encoded = buf.Bytes()
	})
	return f.encoded, f.encodeErr
}

func (s *ScreenServices) StartCaptureService() (ScreenStatus, error) {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()

	if status := s.GetScreenStatusService(); status.Running {
		return status, ErrCaptureRunning
	}

	if s.done != nil {
		// An earlier worker may still be releasing its display after a failure.
		<-s.done
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	ready := make(chan error, 1)
	s.cancel, s.done = cancel, done

	go func() {
		defer close(done)
		defer cancel()
		backend, next := "custom", s.Source
		if next == nil {
			// Keep native display setup, sampling and cleanup on one thread.
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			if s.captureDXGI(ctx, ready) {
				return
			}
			backend, next = "screenshot", s.CaptureScreenService
		}
		if err := s.captureLoop(ctx, ready, backend, next); err != nil {
			ready <- err
		}
	}()
	// A successful POST guarantees that the first frame is already available.
	err := <-ready
	return s.GetScreenStatusService(), err
}

// Only startup errors are returned to the caller for fallback. A later display
// failure stops the session and leaves the error available via /screen/status.
func (s *ScreenServices) captureLoop(ctx context.Context, ready chan<- error, backend string, next frameSource) error {
	if err := s.captureFrame(backend, next); err != nil {
		return err
	}
	ready <- nil

	ticker := time.NewTicker(time.Second / targetFPS)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if ctx.Err() != nil || s.captureFrame(backend, next) != nil {
				return nil
			}
		}
	}
}

func (s *ScreenServices) StopCaptureService() ScreenStatus {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()

	if s.cancel != nil {
		s.cancel()
		<-s.done
		s.cancel, s.done = nil, nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.latest = nil
	s.status = ScreenStatus{}
	return s.status
}

func (s *ScreenServices) GetScreenStatusService() ScreenStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.status
}

func (s *ScreenServices) GetLatestFrameService() *Frame {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.latest
}

func (s *ScreenServices) CaptureScreenService() (*image.RGBA, error) {
	bounds := screenshot.GetDisplayBounds(0)
	if bounds.Empty() {
		return nil, errors.New("no primary display available")
	}
	return screenshot.CaptureRect(bounds)
}

func (s *ScreenServices) DetectFrameChangeService(img *image.RGBA) bool {
	prev := s.GetLatestFrameService()
	return prev == nil || prev.pixels.Rect != img.Rect ||
		prev.pixels.Stride != img.Stride || !bytes.Equal(prev.pixels.Pix, img.Pix)
}

func (s *ScreenServices) captureFrame(backend string, next frameSource) error {
	start := time.Now()
	img, err := next()
	now := time.Now()
	if err == nil && (img == nil || img.Rect.Empty()) {
		err = errors.New("display returned an empty frame")
	}
	changed := err == nil && s.DetectFrameChangeService(img)

	s.mu.Lock()
	defer s.mu.Unlock()
	idle := err == errNoUpdate && s.status.Running
	if err != nil && !idle {
		s.latest = nil
		s.status = ScreenStatus{LastError: err.Error()}
		return err
	}

	if !s.status.Running {
		s.status = ScreenStatus{Running: true, Backend: backend, TargetFPS: targetFPS, StartedAt: now}
	}
	s.status.Polls++
	if err == nil {
		s.status.CaptureMS = float64(now.Sub(start).Microseconds()) / 1000
		s.status.FramesCaptured++
	}
	if elapsed := now.Sub(s.status.StartedAt).Seconds(); elapsed > 0 {
		s.status.PollFPS = math.Round(float64(s.status.Polls-1)*100/elapsed) / 100
		s.status.FPS = math.Round(float64(s.status.FramesCaptured-1)*100/elapsed) / 100
	}

	if changed {
		s.nextID++
		s.latest = &Frame{ID: s.nextID, Timestamp: now, pixels: img}
		s.status.FramesChanged++
		s.status.FrameID = s.nextID
		s.status.Width = img.Rect.Dx()
		s.status.Height = img.Rect.Dy()
	}
	return nil
}
