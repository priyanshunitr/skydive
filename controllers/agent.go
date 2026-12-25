package controllers

import (
	"net/http"

	"skydive/services"

	"github.com/gin-gonic/gin"
)

type AgentController struct {
	AgentService *services.AgentServices
}

func (a *AgentController) InitAgentControllerRoutes(router *gin.Engine) {
	agent := router.Group("/agent")

	agent.GET("/status", a.GetAgentStatus())
	agent.POST("/start", a.StartAgent())
	agent.POST("/stop", a.StopAgent())
}

func (a *AgentController) GetAgentStatus() gin.HandlerFunc {
	return func(c *gin.Context) {
		data := a.AgentService.GetAgentStatusService()

		c.JSON(http.StatusOK, gin.H{
			"data": data,
		})
	}
}

func (a *AgentController) StartAgent() gin.HandlerFunc {
	return func(c *gin.Context) {
		type StartAgentReq struct {
			Mode string `json:"mode" binding:"required,oneof=sequential concurrent"`
		}

		var startAgentReq StartAgentReq
		if err := c.ShouldBindJSON(&startAgentReq); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "provide a JSON body with mode set to sequential or concurrent",
			})
			return
		}

		data, started := a.AgentService.StartAgentService(startAgentReq.Mode)
		if !started {
			c.JSON(http.StatusConflict, gin.H{
				"error": "agent already running",
				"data":  data,
			})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"data": data,
		})
	}
}

func (a *AgentController) StopAgent() gin.HandlerFunc {
	return func(c *gin.Context) {
		data := a.AgentService.StopAgentService()

		c.JSON(http.StatusOK, gin.H{
			"data": data,
		})
	}
}
