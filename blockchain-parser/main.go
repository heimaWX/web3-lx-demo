package main

import (
	"blockchain-parser/config"
	"blockchain-parser/database"
	"blockchain-parser/parser"
	"blockchain-parser/redis"
	"blockchain-parser/service"
	"log"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	// Load configuration
	cfg := config.LoadConfig()

	// Initialize database
	db, err := database.NewDB(
		cfg.DBHost,
		cfg.DBPort,
		cfg.DBUser,
		cfg.DBPassword,
		cfg.DBName,
	)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer db.Close()

	// Initialize Redis
	redisClient, err := redis.NewRedisClient(
		cfg.RedisHost,
		cfg.RedisPort,
		cfg.RedisPassword,
	)
	if err != nil {
		log.Fatalf("Failed to connect to Redis: %v", err)
	}

	// Initialize blockchain parser
	blockchainParser, err := parser.NewBlockchainParser(cfg, db, redisClient)
	if err != nil {
		log.Fatalf("Failed to initialize blockchain parser: %v", err)
	}

	blockchainParser.Start()

	// Initialize withdrawal service
	if cfg.PrivateKey == "" {
		log.Println("PRIVATE_KEY not set, withdrawal service disabled")
	} else {
		withdrawalService, err := service.NewWithdrawalService(cfg, db)
		if err != nil {
			log.Fatalf("Failed to initialize newWithdrawal: %v", err)
		}
		withdrawalService.Start()
	}

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("Shutting down")
}
