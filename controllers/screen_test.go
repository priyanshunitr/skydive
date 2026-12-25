package controllers

import (
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"testing"

	"skydive/services"

	"github.com/gin-gonic/gin"
)

func TestScreenEndpoints(t *testing.T) {
	service := &services.ScreenServices{Source: func() (*image.RGBA, error) {
		return image.NewRGBA(image.Rect(0, 0, 48, 32)), nil
	}}
	defer service.StopCaptureService()
	router := gin.New()
	controller := &ScreenController{ScreenService: service}
	controller.InitScreenControllerRoutes(router)

	call := func(method, path string, code int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "http://127.0.0.1:8000/screen/"+path, nil)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != code {
			t.Fatalf("%s %s returned %d, want %d", method, path, res.Code, code)
		}
		return res
	}

	call("GET", "latest", 404)
	call("POST", "start", 200)
	call("POST", "start", 409)
	status := call("GET", "status", 200)
	var body struct {
		Data services.ScreenStatus `json:"data"`
	}
	if err := json.Unmarshal(status.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Data.Running || body.Data.FrameID != 1 || body.Data.TargetFPS != 30 {
		t.Fatalf("unexpected screen state: %+v", body.Data)
	}

	res := call("GET", "latest", 200)
	h := res.Header()
	if h.Get("Content-Type") != "image/jpeg" || h.Get("Cache-Control") != "no-store" ||
		h.Get("X-Frame-ID") != "1" || h.Get("X-Captured-At") == "" {
		t.Fatalf("unexpected frame headers: %v", h)
	}
	img, err := jpeg.Decode(res.Body)
	if err != nil || img.Bounds() != image.Rect(0, 0, 48, 32) {
		t.Fatalf("invalid captured image: %v", err)
	}
	call("POST", "stop", 200)
	call("POST", "stop", 200)
	call("GET", "latest", 404)
}

func TestScreenAccessAndUnavailableDisplay(t *testing.T) {
	service := &services.ScreenServices{Source: func() (*image.RGBA, error) {
		return nil, errors.New("no display available")
	}}
	defer service.StopCaptureService()
	router := gin.New()
	controller := &ScreenController{ScreenService: service}
	controller.InitScreenControllerRoutes(router)

	for _, tc := range []struct {
		host, origin string
		code         int
	}{
		{"example.com", "", http.StatusForbidden},
		{"localhost:8000", "https://example.com", http.StatusForbidden},
		{"localhost:8000", "http://localhost:8000", http.StatusServiceUnavailable},
	} {
		req := httptest.NewRequest("POST", "http://"+tc.host+"/screen/start", nil)
		req.Header.Set("Origin", tc.origin)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != tc.code || service.GetScreenStatusService().Running {
			t.Fatalf("host %s, origin %s: got %d, want %d", tc.host, tc.origin, res.Code, tc.code)
		}
	}
}
