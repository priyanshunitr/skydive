package services

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestFrameBackpressure30To2(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var n byte
		screen := &ScreenServices{Source: func() (*image.RGBA, error) {
			img := image.NewRGBA(image.Rect(0, 0, 32, 24))
			n++
			img.Pix[0] = n
			return img, nil
		}}
		defer screen.StopCaptureService()
		if _, err := screen.StartCaptureService(); err != nil {
			t.Fatal(err)
		}

		// The first capture is immediate. Read just before each half-second
		// boundary to avoid racing the next producer tick on the virtual clock.
		time.Sleep(499 * time.Millisecond)
		var last uint64
		for i := uint64(1); i <= 20; i++ {
			if i > 1 {
				time.Sleep(500 * time.Millisecond)
			}
			frame, err := screen.Frames.WaitForFrameService(t.Context(), last)
			if err != nil {
				t.Fatal(err)
			}
			if frame.ID != i*15 || time.Since(frame.Timestamp) > time.Second/30 {
				t.Fatalf("read %d returned frame %d aged %v", i, frame.ID, time.Since(frame.Timestamp))
			}
			last = frame.ID
		}
		status := screen.Frames.GetFrameStatusService()
		if status.Received != 300 || status.Processed != 20 || status.Dropped != 280 ||
			status.Pending || status.Processing || status.Failed != 0 {
			t.Fatalf("unexpected backpressure counters: %+v", status)
		}
		t.Logf("30 FPS producer, 2 FPS reader: received %d, processed %d, dropped %d, last ID %d",
			status.Received, status.Processed, status.Dropped, last)
	})
}

func TestFrameWaitAndStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		screen := &ScreenServices{Source: func() (*image.RGBA, error) {
			return image.NewRGBA(image.Rect(0, 0, 12, 12)), nil
		}}
		defer screen.StopCaptureService()
		status, err := screen.StartCaptureService()
		if err != nil {
			t.Fatal(err)
		}
		wait := func(ctx context.Context) <-chan error {
			result := make(chan error, 1)
			go func() {
				_, err := screen.Frames.WaitForFrameService(ctx, status.FrameID)
				result <- err
			}()
			synctest.Wait()
			return result
		}

		ctx, cancel := context.WithCancel(t.Context())
		canceled := wait(ctx)
		stopped := wait(t.Context())
		time.Sleep(time.Second)
		if s := screen.Frames.GetFrameStatusService(); s.Received != 1 || s.Processed != 0 || !s.Pending {
			t.Fatalf("an idle display should have just one unprocessed frame: %+v", s)
		}
		cancel()
		if err := <-canceled; !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation returned %v", err)
		}
		screen.StopCaptureService()
		if got := screen.Frames.GetFrameStatusService(); got != (FrameStatus{}) {
			t.Fatalf("stop left state behind: %+v", got)
		}
		if _, err := screen.StartCaptureService(); err != nil {
			t.Fatal(err)
		}
		if err := <-stopped; !errors.Is(err, ErrNoFrame) {
			t.Fatalf("waiter crossed capture sessions: %v", err)
		}
	})
}

func TestWaitingReadersShareOneEncode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		frames := &FrameServices{}
		defer frames.clear()
		frames.publish(&Frame{ID: 1, pixels: image.NewRGBA(image.Rect(0, 0, 8, 8))})

		var wg sync.WaitGroup
		results := make([]*ProcessedFrame, 32)
		for i := range results {
			wg.Go(func() {
				frame, err := frames.WaitForFrameService(t.Context(), 1)
				if err != nil {
					t.Error(err)
					return
				}
				results[i] = frame
			})
		}
		synctest.Wait()
		frames.publish(&Frame{ID: 2, pixels: image.NewRGBA(image.Rect(0, 0, 8, 8))})
		wg.Wait()
		for _, frame := range results {
			if frame == nil || frame.ID != 2 || frame != results[0] {
				t.Fatal("readers did not share the same result")
			}
		}
		if s := frames.GetFrameStatusService(); s.Processed != 1 || s.Dropped != 1 {
			t.Fatalf("unexpected shared processing state: %+v", s)
		}
	})
}

func TestBusyEncoderTakesNewestPendingFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		frames := &FrameServices{}
		defer frames.clear()
		makeFrame := func(id uint64) *Frame {
			return &Frame{ID: id, pixels: image.NewRGBA(image.Rect(0, 0, 8, 8))}
		}
		// Reserve the encoder for frame 1 and delay completion until frame 30.
		first := makeFrame(1)
		frames.publish(first)
		frames.mu.Lock()
		job := frames.claimLatest()
		frames.mu.Unlock()

		frames.publish(makeFrame(2))
		result := make(chan *ProcessedFrame, 1)
		go func() {
			frame, err := frames.GetProcessedFrameService(t.Context(), 1)
			if err != nil {
				t.Error(err)
			}
			result <- frame
		}()
		synctest.Wait()
		for id := uint64(3); id <= 30; id++ {
			frames.publish(makeFrame(id))
		}
		busy := frames.GetFrameStatusService()
		frames.process(job, first)
		frame := <-result
		if !busy.Processing || !busy.Pending || busy.Dropped != 28 {
			t.Fatalf("unexpected state during encoding: %+v", busy)
		}
		if frame == nil || frame.ID != 30 || frames.GetFrameStatusService().Processed != 2 {
			t.Fatal("reader did not skip directly from frame 1 to frame 30")
		}
	})
}

func TestPrepareFrameDimensions(t *testing.T) {
	frames := &FrameServices{}
	for _, tc := range []struct{ w, h, wantW, wantH int }{
		{3840, 2160, 1280, 720},
		{1080, 1920, 720, 1280},
		{800, 600, 800, 600},
		{3000, 1, 1280, 1},
	} {
		raw := &Frame{
			ID: 7, Timestamp: time.Now(),
			pixels: image.NewRGBA(image.Rect(0, 0, tc.w, tc.h)),
		}
		frame, err := frames.prepareFrame(raw)
		if err != nil {
			t.Fatal(err)
		}
		info, err := jpeg.DecodeConfig(bytes.NewReader(frame.JPEG))
		if err != nil {
			t.Fatal(err)
		}
		if info.Width != tc.wantW || info.Height != tc.wantH ||
			frame.Width != info.Width || frame.Height != info.Height ||
			frame.SourceWidth != tc.w || frame.SourceHeight != tc.h ||
			frame.ID != raw.ID || frame.Timestamp != raw.Timestamp {
			t.Fatalf("input %dx%d returned %dx%d or inconsistent metadata", tc.w, tc.h, info.Width, info.Height)
		}
	}
}

// Compare the two JPEG paths on the same generated 4K pixels. Each iteration
// uses a new Frame so the full-resolution JPEG cache cannot mask encode cost.
func BenchmarkFrame4K(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 3840, 2160))
	for y := range img.Rect.Dy() {
		for x := range img.Rect.Dx() {
			i := img.PixOffset(x, y)
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = byte(x/8), byte(y/8), byte(x/32+y/16), 255
			if y%28 < 3 && x%480 < 300 {
				img.Pix[i], img.Pix[i+1], img.Pix[i+2] = 240, 240, 240
			}
		}
	}
	b.Run("full", func(b *testing.B) {
		var size int
		for b.Loop() {
			frame := &Frame{pixels: img}
			data, err := frame.JPEG()
			if err != nil {
				b.Fatal(err)
			}
			size = len(data)
		}
		b.ReportMetric(float64(size), "bytes/jpeg")
	})
	b.Run("processed", func(b *testing.B) {
		var size int
		frames := &FrameServices{}
		for b.Loop() {
			frame, err := frames.prepareFrame(&Frame{pixels: img})
			if err != nil {
				b.Fatal(err)
			}
			size = len(frame.JPEG)
		}
		b.ReportMetric(float64(size), "bytes/jpeg")
	})
}
