package controllers

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"skydive/services"

	"github.com/gin-gonic/gin"
)

type ScreenController struct {
	ScreenService *services.ScreenServices
}

func (s *ScreenController) InitScreenControllerRoutes(router *gin.Engine) {
	screen := router.Group("/screen")
	screen.Use(s.localScreenAccess())

	screen.POST("/start", s.StartCapture())
	screen.POST("/stop", s.StopCapture())
	screen.GET("/status", s.GetScreenStatus())
	screen.GET("/latest", s.GetLatestFrame())
}

func (s *ScreenController) localScreenAccess() gin.HandlerFunc {
	protection := http.NewCrossOriginProtection()
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		c.Header("Cross-Origin-Resource-Policy", "same-origin")

		host := (&url.URL{Host: c.Request.Host}).Hostname()
		if (host != "127.0.0.1" && host != "localhost") || protection.Check(c.Request) != nil {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "local screen access only"})
			return
		}
		c.Next()
	}
}

func (s *ScreenController) StartCapture() gin.HandlerFunc {
	return func(c *gin.Context) {
		data, err := s.ScreenService.StartCaptureService()
		if err != nil {
			code := http.StatusServiceUnavailable
			if errors.Is(err, services.ErrCaptureRunning) {
				code = http.StatusConflict
			}
			c.JSON(code, gin.H{"error": err.Error(), "data": data})
			return
		}

		c.JSON(http.StatusOK, gin.H{"data": data})
	}
}

func (s *ScreenController) StopCapture() gin.HandlerFunc {
	return func(c *gin.Context) {
		data := s.ScreenService.StopCaptureService()
		c.JSON(http.StatusOK, gin.H{"data": data})
	}
}

func (s *ScreenController) GetScreenStatus() gin.HandlerFunc {
	return func(c *gin.Context) {
		data := s.ScreenService.GetScreenStatusService()
		c.JSON(http.StatusOK, gin.H{"data": data})
	}
}

func (s *ScreenController) GetLatestFrame() gin.HandlerFunc {
	return func(c *gin.Context) {
		frame := s.ScreenService.GetLatestFrameService()
		if frame == nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "no screen frame available"})
			return
		}

		data, err := frame.JPEG()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "could not encode screen frame"})
			return
		}

		c.Header("X-Frame-ID", strconv.FormatUint(frame.ID, 10))
		c.Header("X-Captured-At", frame.Timestamp.UTC().Format(time.RFC3339Nano))
		c.Data(http.StatusOK, "image/jpeg", data)
	}
}
