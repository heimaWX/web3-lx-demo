package controller

import (
	"github.com/gin-gonic/gin"
	"go-staking-interaction-lx1/adapter"
	"go-staking-interaction-lx1/dto"
	log2 "go-staking-interaction-lx1/logger"
	"go-staking-interaction-lx1/service"
	"go-staking-interaction-lx1/utils"
	"log"
	"math/big"
	"net/http"
)

func GenerateMultiWallets(c *gin.Context) {
	var request dto.AirdropRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(500, gin.H{"msg": "request body invalid", "err": err})
	}
	wallets, err := service.GetMultiWallets(request.Count)
	if err != nil {
		c.JSON(500, gin.H{"msg": "generate wallet failed", "err": err})
	}
	c.JSON(200, gin.H{"msg": "generate success!", "data": wallets})
}

func AirdropERC20(c *gin.Context) {
	logger := log2.GetLogger()
	var request dto.AirdropRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.AbortWithStatusJSON(500, gin.H{"msg": "request body invalid", "err": err})
	}

	reqCount := request.Count
	reqBatchSize := request.BatchSize
	reqAmount := request.Amount
	if reqCount <= 0 {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"msg": "count 必须大于 0"})
		return
	}
	if reqBatchSize <= 0 {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"msg": "batchSize 必须大于 0"})
		return
	}
	if reqAmount == nil || reqAmount.Cmp(big.NewInt(0)) <= 0 {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"msg": "amount 必须大于 0"})
		return
	}

	amountArray, err := utils.GenerateRandomAmount(reqCount, reqAmount)
	if err != nil {
		log.Fatalf("failed to generate random amounts: %v", err)
	}
	client, err := adapter.NewAirdropInitEthClient()
	if err != nil {
		c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"msg": "client init failed", "err": err})
		return
	}
	airdropService := service.NewAirdropService(client, logger)
	responses, err := airdropService.AirdropERC20(reqCount, reqBatchSize, amountArray)
	if err != nil {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"msg": "Airdrop failed", "err": err})
		return
	}
	c.JSON(http.StatusOK, responses)
}
