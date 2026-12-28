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
		adminAgentRoute.GET("/:id/wholesale-rules", middleware.AdminAuth(), controller.AdminGetAgentWholesaleRules)
		adminAgentRoute.PUT("/:id/wholesale-rules", middleware.RootAuth(), controller.AdminUpdateAgentWholesaleRules)
		adminAgentRoute.GET("/:id/reconcile", middleware.AdminAuth(), controller.AdminGetAgentReconcile)
		adminAgentRoute.GET("/:id/reconcile-tree", middleware.AdminAuth(), controller.AdminGetAgentReconcileTree)
		adminAgentRoute.POST("/:id/profit/settle-now", middleware.RootAuth(), controller.AdminSettleAgentProfitNow)
	}

	adminAgentAppRoute := apiRouter.Group("/admin/agent-applications")
	adminAgentAppRoute.Use(middleware.DisableCache())
	{
		adminAgentAppRoute.GET("", middleware.AdminAuth(), controller.AdminListAgentApplications)
		adminAgentAppRoute.POST("/:id/approve", middleware.RootAuth(), controller.AdminApproveAgentApplication)
		adminAgentAppRoute.POST("/:id/reject", middleware.RootAuth(), controller.AdminRejectAgentApplication)
	}

	agentAppRoute := apiRouter.Group("/agent/application")
	agentAppRoute.Use(middleware.DisableCache(), middleware.UserAuth())
	{
		agentAppRoute.GET("/eligibility", controller.AgentGetApplicationEligibility)
		agentAppRoute.GET("/check-availability", middleware.AgentApplicationCheckRateLimit(), controller.AgentCheckApplicationAvailability)
		agentAppRoute.GET("/mine", controller.AgentListMyApplications)
		agentAppRoute.POST("", middleware.UserCriticalRateLimit("agent_apply"), controller.AgentSubmitApplication)
		agentAppRoute.POST("/:id/withdraw", middleware.UserCriticalRateLimit("agent_apply_withdraw"), controller.AgentWithdrawApplication)
		agentAppRoute.POST("/abandon-pending-orders", middleware.UserCriticalRateLimit("agent_apply_abandon_orders"), controller.AgentAbandonPendingOrders)
	}

	agentOAuthRoute := apiRouter.Group("/agent/oauth")
	agentOAuthRoute.Use(middleware.DisableCache())
	{
		anonymousBodyLimit := middleware.AnonymousRequestBodyLimit()
		agentOAuthRoute.POST("/start", middleware.CriticalRateLimit(), middleware.TryUserAuth(), anonymousBodyLimit, controller.AgentOAuthStart)
		agentOAuthRoute.GET("/callback/:provider", middleware.CriticalRateLimit(), controller.AgentOAuthCallback)
		agentOAuthRoute.POST("/exchange", middleware.SessionCookieOriginGuard(), middleware.CriticalRateLimit(), middleware.TryUserAuth(), anonymousBodyLimit, controller.AgentOAuthExchange)
	}

	agentReadRoute := apiRouter.Group("/agent")
	agentReadRoute.Use(middleware.DisableCache(), middleware.UserAuth(), middleware.AgentAuth(true))
	{
		agentReadRoute.GET("/overview", controller.AgentGetOverview)
		agentReadRoute.GET("/reconcile", controller.AgentGetReconcile)
		agentReadRoute.GET("/sub-users", controller.AgentListSubUsers)
		agentReadRoute.GET("/sub-users/:user_id/logs", controller.AgentGetSubUserLogs)
		agentReadRoute.GET("/sub-agents", controller.AgentListSubAgents)
		agentReadRoute.GET("/sub-agents/:id/wholesale-rules", controller.AgentGetSubAgentWholesaleRules)
		agentReadRoute.GET("/sub-agents/:id/reconcile", controller.AgentGetSubAgentReconcile)
		agentReadRoute.GET("/pricing/catalog", controller.AgentGetPricingCatalog)
		agentReadRoute.GET("/pricing/templates", controller.AgentListPricingTemplates)
		agentReadRoute.GET("/pricing/templates/:id/rules", controller.AgentGetPricingTemplateRules)
		agentReadRoute.GET("/ledger", controller.AgentListLedger)
		agentReadRoute.GET("/profits", controller.AgentListProfits)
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
		agentWriteRoute.POST("/sub-agents", middleware.UserCriticalRateLimit("agent_sub_agent_create"), controller.AgentCreateSubAgent)
		agentWriteRoute.PUT("/sub-agents/:id", controller.AgentUpdateSubAgent)
		agentWriteRoute.PUT("/sub-agents/:id/wholesale-rules", controller.AgentUpdateSubAgentWholesaleRules)
		agentWriteRoute.POST("/sub-agents/:id/transfer", controller.AgentTransferToSubAgent)
		agentWriteRoute.POST("/sub-agents/:id/recall", controller.AgentRecallFromSubAgent)
		agentWriteRoute.POST("/pricing/templates", controller.AgentCreatePricingTemplate)
		agentWriteRoute.PUT("/pricing/templates/:id", controller.AgentUpdatePricingTemplate)
		agentWriteRoute.DELETE("/pricing/templates/:id", controller.AgentDeletePricingTemplate)
		agentWriteRoute.PUT("/pricing/templates/:id/rules", controller.AgentUpdatePricingTemplateRules)
		agentWriteRoute.POST("/pricing/templates/:id/batch-bind", controller.AgentBatchBindPricingTemplate)
		agentWriteRoute.PUT("/site-config", controller.AgentUpdateSiteConfig)
	}
}
