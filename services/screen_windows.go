//go:build windows && amd64

package services

import (
	"context"
	"errors"
	"image"
	"time"

	"github.com/kbinani/screenshot"
	"github.com/kirides/go-d3d/d3d11"
	"github.com/kirides/go-d3d/outputduplication"
	"github.com/kirides/go-d3d/win"
)

// captureDXGI returns false when desktop duplication cannot open the primary
// display. The caller can then use the portable screenshot backend.
func (s *ScreenServices) captureDXGI(ctx context.Context, ready chan<- error) bool {
	previous, err := win.SetThreadDpiAwarenessContext(win.DpiAwarenessContextPerMonitorAwareV2)
	if err != nil {
		return false
	}
	defer win.SetThreadDpiAwarenessContext(int32(previous))

	device, deviceContext, err := d3d11.NewD3D11Device()
	if err != nil || device == nil || deviceContext == nil {
		return false
	}
	defer device.Release()
	defer deviceContext.Release()

	display, err := outputduplication.NewIDXGIOutputDuplication(device, deviceContext, 0)
	if err != nil {
		return false
	}
	defer display.Release()

	bounds, err := display.GetBounds()
	if err != nil || bounds.Empty() || bounds != screenshot.GetDisplayBounds(0) {
		return false
	}

	// The first notification may only describe the mouse cursor. Wait briefly
	// for desktop pixels, then poll without blocking on subsequent ticks.
	var buffer *image.RGBA
	first := true
	next := func() (*image.RGBA, error) {
		if buffer == nil {
			buffer = image.NewRGBA(bounds)
		}
		var err error
		if first {
			first = false
			deadline := time.Now().Add(300 * time.Millisecond)
			for {
				err = display.GetImage(buffer, 50)
				if !errors.Is(err, outputduplication.ErrNoImageYet) || time.Now().After(deadline) {
					break
				}
			}
		} else {
			err = display.GetImage(buffer, 0)
		}
		if errors.Is(err, outputduplication.ErrNoImageYet) {
			return nil, errNoUpdate
		}
		if err != nil {
			return nil, err
		}
		// Hand ownership to the frame. Never overwrite a reader's pixels.
		img := buffer
		buffer = nil
		return img, nil
	}
	return s.captureLoop(ctx, ready, "dxgi", next) == nil
}
