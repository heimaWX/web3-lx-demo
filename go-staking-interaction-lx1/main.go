package main

import (
	"context"
	"fmt"
	"github.com/sirupsen/logrus"
	"go-staking-interaction-lx1/adapter"
	"go-staking-interaction-lx1/common/config"
	"go-staking-interaction-lx1/logger"
	srouter "go-staking-interaction-lx1/router"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	conf := config.Get()
	log := logger.GetLogger().WithFields(logrus.Fields{
		"module": "main",                     // 主模块名
		"env":    conf.AppConfig.Environment, // 环境
		"pid":    os.Getpid(),                // 进程号
	})

	log.WithFields(logrus.Fields{
		"action": "init_db",
	}).Info("MySQL database connected.")

	router := srouter.InitRouter()
	server := &http.Server{
		Addr:    fmt.Sprintf(":%d", conf.AppConfig.Port),
		Handler: router,
	}
	log.WithFields(logrus.Fields{
		"action": "listen",
		"port":   conf.AppConfig.Port,
		"detail": "server ready",
	}).Info("Listening and serving HTTP.")

	go func() {
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal("Error starting server :", err)
		}
	}()
	clientInfo, err := adapter.NewStackInitEthClient()
	if err != nil {
		log.WithFields(logrus.Fields{
			"action":     "serve_http",
			"error_code": "HTTP_SERVE_FAIL",
			"detail":     err.Error(),
		}).Fatal("Error starting server")
	}
	defer clientInfo.CloseEthClient()

	// 创建系统信号接收器
	signalChan := make(chan os.Signal)
	signal.Notify(signalChan, os.Interrupt, syscall.SIGINT, syscall.SIGTERM)
	<-signalChan
	log.Println("shutdown server...")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		log.WithFields(logrus.Fields{
			"action":     "shutdown_http",
			"error_code": "HTTP_SHUTDOWN_FAIL",
			"detail":     err.Error(),
		}).Error("Server shutdown error")
	}
	log.WithFields(logrus.Fields{
		"action": "exit",
		"detail": "Server exiting",
	}).Info("Server exiting")
}
