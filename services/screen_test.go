package services

import (
	"errors"
	"image"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// These tests use a virtual clock and generated pixels, never the real desktop.
func TestLatestFrameReplacesBacklog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var n byte
		service := &ScreenServices{Source: func() (*image.RGBA, error) {
			n++
			img := image.NewRGBA(image.Rect(0, 0, 32, 24))
			img.Pix[0] = n
			return img, nil
		}}
		defer service.StopCaptureService()
		if _, err := service.StartCaptureService(); err != nil {
			t.Fatal(err)
		}
		first := service.GetLatestFrameService()
		// The reader keeps frame 1 for a second while the producer keeps running.
		time.Sleep(time.Second)
		synctest.Wait()
		latest := service.GetLatestFrameService()
		status := service.GetScreenStatusService()
		if first.ID != 1 || first.pixels.Pix[0] != 1 || latest.ID != 31 || latest.pixels.Pix[0] != 31 {
			t.Fatalf("expected frames 1 and 31, got %d and %d", first.ID, latest.ID)
		}
		if status.FPS != 30 || status.PollFPS != 30 || status.FramesChanged != 31 {
			t.Fatalf("unexpected metrics: %+v", status)
		}

		service.StopCaptureService()
		time.Sleep(time.Second)
		if n != 31 || service.GetLatestFrameService() != nil || service.GetScreenStatusService().Running {
			t.Fatal("capture continued or retained a frame after stop")
		}
		restarted, err := service.StartCaptureService()
		if err != nil || restarted.FrameID <= latest.ID || restarted.FramesCaptured != 1 {
			t.Fatalf("restart: %+v, %v", restarted, err)
		}
	})
}

func TestScreenChangesAndIdlePolls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		service := &ScreenServices{Source: func() (*image.RGBA, error) {
			calls++
			switch calls {
			case 3:
				return nil, errNoUpdate
			case 4:
				return image.NewRGBA(image.Rect(0, 0, 16, 32)), nil
			default:
				return image.NewRGBA(image.Rect(0, 0, 32, 16)), nil
			}
		}}
		defer service.StopCaptureService()
		if _, err := service.StartCaptureService(); err != nil {
			t.Fatal(err)
		}
		first := service.GetLatestFrameService()
		time.Sleep(70 * time.Millisecond)
		synctest.Wait()
		status := service.GetScreenStatusService()
		if status.Polls != 3 || status.FramesCaptured != 2 || status.FramesChanged != 1 ||
			service.GetLatestFrameService() != first {
			t.Fatalf("duplicate or idle poll published a frame: %+v", status)
		}
		time.Sleep(35 * time.Millisecond)
		synctest.Wait()
		status = service.GetScreenStatusService()
		if status.FramesChanged != 2 || status.Width != 16 || status.Height != 32 {
			t.Fatalf("missed display resize: %+v", status)
		}
	})
}

func TestCaptureFailureClearsFrameAndAllowsRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		service := &ScreenServices{Source: func() (*image.RGBA, error) {
			calls++
			if calls == 2 {
				return nil, errors.New("display disconnected")
			}
			return image.NewRGBA(image.Rect(0, 0, 8, 8)), nil
		}}
		defer service.StopCaptureService()
		if _, err := service.StartCaptureService(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(40 * time.Millisecond)
		synctest.Wait()
		status := service.GetScreenStatusService()
		if status.Running || status.LastError == "" || service.GetLatestFrameService() != nil {
			t.Fatalf("unexpected status after failure: %+v", status)
		}
		if status, err := service.StartCaptureService(); err != nil || status.LastError != "" || !status.Running {
			t.Fatalf("restart after failure: %+v, %v", status, err)
		}
	})
}

func TestConcurrentCaptureStartsAndReaders(t *testing.T) {
	service := &ScreenServices{Source: func() (*image.RGBA, error) {
		return image.NewRGBA(image.Rect(0, 0, 16, 16)), nil
	}}
	defer service.StopCaptureService()
	var wg sync.WaitGroup
	results := make(chan error, 16)
	for range cap(results) {
		wg.Go(func() {
			_, err := service.StartCaptureService()
			results <- err
			frame := service.GetLatestFrameService()
			if data, err := frame.JPEG(); err != nil || len(data) == 0 {
				t.Errorf("invalid JPEG: %v", err)
			}
		})
	}
	wg.Wait()
	close(results)
	started := 0
	for err := range results {
		if err == nil {
			started++
		} else if !errors.Is(err, ErrCaptureRunning) {
			t.Fatal(err)
		}
	}
	if started != 1 {
		t.Fatalf("got %d successful starts, want one", started)
	}
}

func TestStopWaitsForInFlightCapture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		inFlight := make(chan struct{})
		release := make(chan struct{})
		service := &ScreenServices{Source: func() (*image.RGBA, error) {
			calls++
			if calls == 2 {
				close(inFlight)
				<-release
			}
			return image.NewRGBA(image.Rect(0, 0, 8, 8)), nil
		}}
		if _, err := service.StartCaptureService(); err != nil {
			t.Fatal(err)
		}
		<-inFlight
		stopped := make(chan struct{})
		go func() {
			service.StopCaptureService()
			close(stopped)
		}()
		synctest.Wait()
		select {
		case <-stopped:
			t.Error("stop returned before the pending capture finished")
		default:
		}
		close(release)
		<-stopped
		if service.GetLatestFrameService() != nil || calls != 2 {
			t.Fatal("pending capture left a frame or began another capture")
		}
	})
}
