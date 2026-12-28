package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-gonic/gin"
)

func registerBotInternalRoutes(router *gin.Engine) {
	botRouter := router.Group("/api/internal/bot")
	botRouter.Use(
		middleware.RouteTag("bot_internal"),
		middleware.DisableCache(),
		middleware.BodyStorageCleanup(),
		middleware.BotInternalAuth(),
	)
	{
		botRouter.GET("/users/lookup", controller.BotInternalLookupUsers)
		botRouter.POST("/wallet/adjust", controller.BotInternalAdjustWallet)
		botRouter.POST("/grant-quota", controller.BotInternalGrantQuota)
	}
}
