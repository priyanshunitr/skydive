package controllers

import (
	"encoding/json"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"testing"

	"skydive/services"

	"github.com/gin-gonic/gin"
)

func TestFrameEndpoints(t *testing.T) {
	// Reuse an immutable test image. No real desktop access is needed.
	img := image.NewRGBA(image.Rect(0, 0, 1600, 900))
	screen := &services.ScreenServices{Source: func() (*image.RGBA, error) { return img, nil }}
	defer screen.StopCaptureService()
	router := gin.New()
	screenController := &ScreenController{ScreenService: screen}
	screenController.InitScreenControllerRoutes(router)
	frameController := &FrameController{FrameService: &screen.Frames}
	frameController.InitFrameControllerRoutes(router)

	call := func(method, path string, code int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "http://127.0.0.1:8000"+path, nil)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != code {
			t.Fatalf("%s %s returned %d, want %d", method, path, res.Code, code)
		}
		return res
	}
	call("GET", "/frames/latest", 404)
	call("POST", "/screen/start", 200)
	call("GET", "/frames/latest?after=-1", 400)
	call("GET", "/frames/latest?after=abc", 400)
	preview := call("GET", "/frames/latest", 200)
	h := preview.Header()
	if h.Get("Content-Type") != "image/jpeg" || h.Get("X-Frame-ID") != "1" ||
		h.Get("X-Source-Width") != "1600" || h.Get("X-Source-Height") != "900" ||
		h.Get("X-Frame-Width") != "1280" || h.Get("X-Frame-Height") != "720" ||
		h.Get("Cache-Control") != "no-store" || h.Get("Cross-Origin-Resource-Policy") != "same-origin" {
		t.Fatalf("unexpected processed headers: %v", h)
	}
	size := preview.Body.Len()
	decoded, err := jpeg.Decode(preview.Body)
	if err != nil || decoded.Bounds() != image.Rect(0, 0, 1280, 720) {
		t.Fatalf("invalid processed JPEG: %v", err)
	}
	raw := call("GET", "/screen/latest", 200)
	info, err := jpeg.DecodeConfig(raw.Body)
	if err != nil || info.Width != 1600 || info.Height != 900 ||
		h.Get("X-Captured-At") == "" || h.Get("X-Captured-At") != raw.Header().Get("X-Captured-At") {
		t.Fatalf("raw frame or timestamp changed: %v", err)
	}
	call("GET", "/frames/latest?after=0", 200)
	if res := call("GET", "/frames/latest?after=1", 204); res.Body.Len() != 0 {
		t.Fatal("unchanged frame returned a body")
	}
	status := call("GET", "/frames/status", 200)
	var body struct {
		Data services.FrameStatus `json:"data"`
	}
	if err := json.Unmarshal(status.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Data.Processed != 1 || body.Data.JPEGBytes != size || body.Data.ProcessedID != 1 {
		t.Fatalf("unexpected processing metrics: %+v", body.Data)
	}
	foreign := httptest.NewRequest(http.MethodGet, "http://example.com/frames/latest", nil)
	denied := httptest.NewRecorder()
	router.ServeHTTP(denied, foreign)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("non-local host returned %d", denied.Code)
	}
	call("POST", "/screen/stop", 200)
	call("GET", "/frames/latest", 404)
}
