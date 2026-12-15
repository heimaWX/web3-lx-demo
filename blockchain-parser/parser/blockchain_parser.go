package parser

import (
	"context"
	"log"
	"math/big"
	"strings"
	"time"

	"blockchain-parser/config"
	"blockchain-parser/database"
	"blockchain-parser/redis"
	"blockchain-parser/types"
	"blockchain-parser/utils"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"
)

const ERC20_ABI_JSON = `[{"anonymous":false,"inputs":[{"indexed":true,"name":"from","type":"address"},{"indexed":true,"name":"to","type":"address"},{"indexed":false,"name":"value","type":"uint256"}],"name":"Transfer","type":"event"},{"constant":false,"inputs":[{"name":"_to","type":"address"},{"name":"_value","type":"uint256"}],"name":"transfer","outputs":[{"name":"","type":"bool"}],"payable":false,"stateMutability":"nonpayable","type":"function"},{"constant":true,"inputs":[],"name":"decimals","outputs":[{"name":"","type":"uint8"}],"payable":false,"stateMutability":"view","type":"function"}]`

type BlockchainParser struct {
	client             *ethclient.Client
	usdtABI            abi.ABI
	projectAddress     common.Address
	usdtAddress        common.Address
	db                 *database.DB
	redis              *redis.RedisClient
	scanInterval       time.Duration
	confirmationBlocks int64
	isProcessing       bool
}

func NewBlockchainParser(cfg *config.Config, db *database.DB, redis *redis.RedisClient) (*BlockchainParser, error) {
	client, err := ethclient.Dial(cfg.RPCURL)
	if err != nil {
		return nil, err
	}

	usdtABI, err := abi.JSON(strings.NewReader(ERC20_ABI_JSON))
	if err != nil {
		return nil, err
	}

	return &BlockchainParser{
		client:             client,
		usdtABI:            usdtABI,
		projectAddress:     common.HexToAddress(cfg.ProjectAddress),
		usdtAddress:        common.HexToAddress(cfg.USDTAddress),
		db:                 db,
		redis:              redis,
		scanInterval:       time.Duration(cfg.ScanInterval) * time.Millisecond,
		confirmationBlocks: int64(cfg.ConfirmationBlocks),
	}, nil
}

func (p *BlockchainParser) Start() {
	go p.processBlocks()
	log.Println("Blockchain parser started")
}

func (p *BlockchainParser) processBlocks() {
	ticker := time.NewTicker(p.scanInterval)
	defer ticker.Stop()

	for range ticker.C {
		if p.isProcessing {
			continue
		}

		p.isProcessing = true
		if err := p.processNewBlocks(); err != nil {
			log.Printf("Error processing blocks: %v", err)
		}
		p.isProcessing = false
	}
}

func (p *BlockchainParser) processNewBlocks() error {
	lastBlock, err := p.redis.GetLastProcessedBlock()
	if err != nil {
		return err
	}

	header, err := p.client.HeaderByNumber(context.Background(), nil)
	if err != nil {
		return err
	}

	currentBlock := header.Number.Int64()
	confirmedBlock := currentBlock - p.confirmationBlocks

	// First run: start from the latest confirmed block instead of scanning from genesis
	if lastBlock == 0 {
		lastBlock = confirmedBlock - 1
	}

	if lastBlock >= confirmedBlock {
		return nil
	}

	log.Printf("Processing blocks from %d to %d", lastBlock+1, confirmedBlock)

	for blockNumber := lastBlock + 1; blockNumber <= confirmedBlock; blockNumber++ {
		if err := p.processBlock(big.NewInt(blockNumber)); err != nil {
			log.Printf("Error processing block %d: %v", blockNumber, err)
			continue
		}
		if err := p.redis.SetLastProcessedBlock(blockNumber); err != nil {
			log.Printf("Error setting last processed block: %v", err)
		}
	}

	return nil
}

func (p *BlockchainParser) processBlock(blockNumber *big.Int) error {
	block, err := p.client.BlockByNumber(context.Background(), blockNumber)
	if err != nil {
		return err
	}

	for _, tx := range block.Transactions() {
		if tx.To() == nil {
			continue
		}

		if tx.To().Hex() == p.projectAddress.Hex() || tx.To().Hex() == p.usdtAddress.Hex() {
			if err := p.processTransaction(tx, blockNumber); err != nil {
				log.Printf("Error processing transaction %s: %v", tx.Hash().Hex(), err)
			}
		}
	}

	return nil
}

func (p *BlockchainParser) processTransaction(tx *ethtypes.Transaction, blockNumber *big.Int) error {
	txHash := tx.Hash().Hex()

	if processing, err := p.redis.IsTxProcessing(txHash); err != nil || processing {
		return err
	}

	if err := p.redis.SetTxProcessing(txHash, 5*time.Minute); err != nil {
		return err
	}
	defer p.redis.RemoveTxProcessing(txHash)

	receipt, err := p.client.TransactionReceipt(context.Background(), tx.Hash())
	if err != nil {
		return err
	}

	// Check if transaction already exists
	if exists, err := p.db.TransactionExists(txHash); err != nil || exists {
		return err
	}

	// Process BNB transfer
	if len(tx.Data()) == 0 && tx.Value().Sign() > 0 {
		return p.processBNBTransfer(tx, receipt, blockNumber)
	}

	// Process ERC20 transfer
	if len(tx.Data()) > 0 && tx.To().Hex() == p.usdtAddress.Hex() {
		return p.processERC20Transfer(tx, receipt, blockNumber)
	}

	return nil
}

func (p *BlockchainParser) processBNBTransfer(tx *ethtypes.Transaction, receipt *ethtypes.Receipt, blockNumber *big.Int) error {
	from, err := getTransactionFrom(tx)
	if err != nil {
		return err
	}

	user, err := p.findUserByAddress(from)
	if err != nil || user == nil {
		log.Printf("No user found for address %s", from)
		return err
	}

	// Save transaction
	transaction := &types.Transaction{
		TxHash:      tx.Hash().Hex(),
		BlockNumber: blockNumber.Int64(),
		FromAddress: from,
		ToAddress:   tx.To().Hex(),
		Value:       tx.Value(),
		TokenSymbol: "BNB",
		Status:      int(receipt.Status),
		CreatedTime: time.Now(),
	}

	if err := p.db.SaveTransaction(transaction); err != nil {
		return err
	}

	// Update user balance if transaction succeeded
	if receipt.Status == 1 {
		if err := p.db.UpdateAccountBalance(user.ID, "BNB", tx.Value()); err != nil {
			return err
		}
		log.Printf("Updated BNB balance for user %d: +%s BNB", user.ID, utils.FormatWeiToEther(tx.Value()).String())
	}

	return nil
}

func (p *BlockchainParser) processERC20Transfer(tx *ethtypes.Transaction, receipt *ethtypes.Receipt, blockNumber *big.Int) error {
	// Parse Transfer events
	for _, vLog := range receipt.Logs {
		if vLog.Address.Hex() != p.usdtAddress.Hex() {
			continue
		}

		if len(vLog.Topics) < 3 {
			continue
		}

		event, err := p.usdtABI.EventByID(vLog.Topics[0])
		if err != nil || event.Name != "Transfer" {
			continue
		}

		transferEvent := struct {
			From  common.Address
			To    common.Address
			Value *big.Int
		}{}

		// from/to are indexed, so they live in Topics; only value is in Data
		if err := p.usdtABI.UnpackIntoInterface(&transferEvent, "Transfer", vLog.Data); err != nil {
			continue
		}
		transferEvent.From = common.BytesToAddress(vLog.Topics[1].Bytes())
		transferEvent.To = common.BytesToAddress(vLog.Topics[2].Bytes())

		// Check if transfer is to project address
		if transferEvent.To.Hex() != p.projectAddress.Hex() {
			continue
		}

		user, err := p.findUserByAddress(transferEvent.From.Hex())
		if err != nil || user == nil {
			log.Printf("No user found for address %s", transferEvent.From.Hex())
			continue
		}

		// Save transaction
		transaction := &types.Transaction{
			TxHash:       tx.Hash().Hex(),
			BlockNumber:  blockNumber.Int64(),
			FromAddress:  transferEvent.From.Hex(),
			ToAddress:    transferEvent.To.Hex(),
			Value:        transferEvent.Value,
			TokenAddress: p.usdtAddress.Hex(),
			TokenSymbol:  "USDT",
			Status:       int(receipt.Status),
			CreatedTime:  time.Now(),
		}

		if err := p.db.SaveTransaction(transaction); err != nil {
			return err
		}

		// Update user balance if transaction succeeded
		if receipt.Status == 1 {
			if err := p.db.UpdateAccountBalance(user.ID, "USDT", transferEvent.Value); err != nil {
				return err
			}
			log.Printf("Updated USDT balance for user %d: +%s USDT", user.ID, utils.FormatWeiToUSDT(transferEvent.Value).String())
		}
	}

	return nil
}

func (p *BlockchainParser) findUserByAddress(address string) (*types.Account, error) {
	// Check cache first
	if userID, err := p.redis.GetCachedUserByAddress(address); err == nil && userID > 0 {
		// We only have ID from cache, need to get full account info from DB
		// For simplicity, we'll just query DB again
	}

	user, err := p.db.GetAccountByAddress(address)
	if err != nil {
		return nil, err
	}

	if user != nil {
		if err := p.redis.CacheUserAddress(address, user.ID); err != nil {
			log.Printf("Error caching user address: %v", err)
		}
	}

	return user, nil
}

func getTransactionFrom(tx *ethtypes.Transaction) (string, error) {
	from, err := ethtypes.Sender(ethtypes.LatestSignerForChainID(tx.ChainId()), tx)
	if err != nil {
		return "", err
	}
	return from.Hex(), nil
}
