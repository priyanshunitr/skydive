package main

import (
	"log"
	"net/http"

	"skydive/controllers"
	"skydive/services"

	"github.com/gin-gonic/gin"
)

func main() {
	router := setupRouter()

	if err := router.Run("127.0.0.1:8000"); err != nil {
		log.Fatal(err)
	}
}

func setupRouter() *gin.Engine {
	router := gin.Default()
	if err := router.SetTrustedProxies(nil); err != nil {
		log.Fatal(err)
	}

	router.GET("/ping", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"message": "pong from gin",
		})
	})

	agentService := &services.AgentServices{}
	agentController := &controllers.AgentController{
		AgentService: agentService,
	}
	agentController.InitAgentControllerRoutes(router)

	screenService := &services.ScreenServices{}
	screenController := &controllers.ScreenController{
		ScreenService: screenService,
	}
	screenController.InitScreenControllerRoutes(router)

	frameController := &controllers.FrameController{
		FrameService: &screenService.Frames,
	}
	frameController.InitFrameControllerRoutes(router)

	return router
}
