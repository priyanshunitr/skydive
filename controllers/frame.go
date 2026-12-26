package controllers

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"skydive/services"

	"github.com/gin-gonic/gin"
)

type FrameController struct {
	FrameService *services.FrameServices
}

func (f *FrameController) InitFrameControllerRoutes(router *gin.Engine) {
	frames := router.Group("/frames")
	frames.Use(localScreenAccess())

	frames.GET("/status", f.GetFrameStatus())
	frames.GET("/latest", f.GetProcessedFrame())
}

func (f *FrameController) GetFrameStatus() gin.HandlerFunc {
	return func(c *gin.Context) {
		data := f.FrameService.GetFrameStatusService()
		c.JSON(http.StatusOK, gin.H{"data": data})
	}
}

func (f *FrameController) GetProcessedFrame() gin.HandlerFunc {
	return func(c *gin.Context) {
		after, err := strconv.ParseUint(c.DefaultQuery("after", "0"), 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "after must be a non-negative frame ID"})
			return
		}

		frame, err := f.FrameService.GetProcessedFrameService(c.Request.Context(), after)
		if c.Request.Context().Err() != nil {
			return
		}
		if errors.Is(err, services.ErrNoFrame) {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "could not process frame"})
			return
		}
		if frame == nil {
			c.Status(http.StatusNoContent)
			return
		}

		c.Header("X-Frame-ID", strconv.FormatUint(frame.ID, 10))
		c.Header("X-Captured-At", frame.Timestamp.UTC().Format(time.RFC3339Nano))
		c.Header("X-Source-Width", strconv.Itoa(frame.SourceWidth))
		c.Header("X-Source-Height", strconv.Itoa(frame.SourceHeight))
		c.Header("X-Frame-Width", strconv.Itoa(frame.Width))
		c.Header("X-Frame-Height", strconv.Itoa(frame.Height))
		c.Data(http.StatusOK, "image/jpeg", frame.JPEG)
	}
}
