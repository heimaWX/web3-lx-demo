package router

import (
	"github.com/gin-gonic/gin"
	"go-staking-interaction-lx1/controller"
)

func InitRouter() *gin.Engine {
	gin.SetMode(gin.DebugMode)
	router := gin.New()
	router.Use(gin.Recovery())

	group := router.Group("/v1")

	staking := group.Group("/staking")
	{
		staking.POST("/stake", controller.Stake)
		staking.POST("/withdraw", controller.Withdraw)
	}

	airdrop := group.Group("/airdropping")
	{
		airdrop.POST("airdroperc20", controller.AirdropERC20)
	}
	return router
}
