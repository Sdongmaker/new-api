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
}
