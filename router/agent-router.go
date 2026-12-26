package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

func registerAgentRoutes(apiRouter *gin.RouterGroup) {
	adminAgentRoute := apiRouter.Group("/admin/agents")
	adminAgentRoute.Use(middleware.DisableCache())
	{
		adminAgentRoute.GET("", middleware.AdminAuth(), controller.AdminListAgents)
		adminAgentRoute.POST("", middleware.RootAuth(), controller.AdminCreateAgent)
		adminAgentRoute.GET("/reserved-prefixes", middleware.AdminAuth(), controller.AdminGetReservedPrefixes)
		adminAgentRoute.GET("/audit-logs", middleware.AdminAuth(), controller.AdminGetAgentAuditLogs)
		adminAgentRoute.GET("/:id", middleware.AdminAuth(), controller.AdminGetAgent)
		adminAgentRoute.PUT("/:id", middleware.RootAuth(), controller.AdminUpdateAgent)
		adminAgentRoute.POST("/:id/fund", middleware.RootAuth(), controller.AdminFundAgent)
	}

	agentReadRoute := apiRouter.Group("/agent")
	agentReadRoute.Use(middleware.DisableCache(), middleware.UserAuth(), middleware.AgentAuth(true))
	{
		agentReadRoute.GET("/sub-users", controller.AgentListSubUsers)
		agentReadRoute.GET("/sub-users/:user_id/logs", controller.AgentGetSubUserLogs)
		agentReadRoute.GET("/ledger", controller.AgentListLedger)
		agentReadRoute.GET("/site-config", controller.AgentGetSiteConfig)
		agentReadRoute.GET("/audit-logs", controller.AgentListAuditLogs)
	}

	agentWriteRoute := apiRouter.Group("/agent")
	agentWriteRoute.Use(middleware.DisableCache(), middleware.UserAuth(), middleware.AgentAuth(false))
	{
		agentWriteRoute.POST("/sub-users", controller.AgentCreateSubUser)
		agentWriteRoute.PUT("/sub-users/:user_id", controller.AgentUpdateSubUser)
		agentWriteRoute.POST("/sub-users/:user_id/reset-password", controller.AgentResetSubUserPassword)
		agentWriteRoute.POST("/sub-users/:user_id/transfer", controller.AgentTransferToSubUser)
		agentWriteRoute.POST("/sub-users/:user_id/recall", controller.AgentRecallFromSubUser)
		agentWriteRoute.PUT("/site-config", controller.AgentUpdateSiteConfig)
	}
}
