package controller

import (
	"github.com/gin-gonic/gin"
	"go-staking-interaction-lx1/adapter"
	"go-staking-interaction-lx1/dto"
	"go-staking-interaction-lx1/service"
	"net/http"
)

func Stake(c *gin.Context) {
	var request dto.StakeRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"msg": "request body invalid", "error": err.Error()})
		return
	}
	client, err := adapter.NewStackInitEthClient()
	if err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"msg": "client init failed", "err": err})
		return
	}
	stakeService := service.NewStakeService(client)
	response, err := stakeService.Stake(request.Amount, request.Period)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"msg": "service failed", "err": err})
	}
	c.JSON(http.StatusOK, gin.H{"msg": "Stake success!", "data": response})
}

func Withdraw(c *gin.Context) {
	var request dto.WithDrawnRequest

	if err := c.ShouldBindJSON(&request); err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"msg": "request body invalid", "error": err.Error()})
		return
	}
	client, err := adapter.NewStackInitEthClient()
	if err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"msg": "client init failed", "err": err})
		return
	}
	stakeService := service.NewStakeService(client)
	response, err := stakeService.Withdraw(&request.Index)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"msg": "withdrawn transaction error", "error": err})
		return
	}
	c.JSON(http.StatusOK, gin.H{"msg": "Withdrawn success!", "data": response})
}
