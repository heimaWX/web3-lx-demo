package service

import (
	"context"
	"fmt"
	"log"
	"math/big"
	"strings"
	"time"

	"blockchain-parser/config"
	"blockchain-parser/database"
	"blockchain-parser/types"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/accounts/abi/bind"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
)

type WithdrawalService struct {
	client       *ethclient.Client
	wallet       *bind.TransactOpts
	usdtAddress  common.Address
	db           *database.DB
	scanInterval time.Duration
}

func NewWithdrawalService(cfg *config.Config, db *database.DB) (*WithdrawalService, error) {
	client, err := ethclient.Dial(cfg.RPCURL)
	if err != nil {
		return nil, err
	}

	privateKey, err := crypto.HexToECDSA(strings.TrimPrefix(cfg.PrivateKey, "0x"))
	if err != nil {
		return nil, err
	}

	chainID := big.NewInt(cfg.ChainID)
	wallet, err := bind.NewKeyedTransactorWithChainID(privateKey, chainID)
	if err != nil {
		return nil, err
	}

	return &WithdrawalService{
		client:       client,
		wallet:       wallet,
		usdtAddress:  common.HexToAddress(cfg.USDTAddress),
		db:           db,
		scanInterval: time.Duration(cfg.ScanInterval) * time.Millisecond,
	}, nil
}

func (s *WithdrawalService) Start() {
	go s.processWithdrawals()
	log.Println("Withdrawal service started")
}

func (s *WithdrawalService) processWithdrawals() {
	ticker := time.NewTicker(s.scanInterval)
	defer ticker.Stop()

	for range ticker.C {
		withdrawals, err := s.db.GetPendingWithdrawals()
		if err != nil {
			log.Printf("Error getting pending withdrawals: %v", err)
			continue
		}

		for _, withdrawal := range withdrawals {
			if err := s.processWithdrawal(withdrawal); err != nil {
				log.Printf("Error processing withdrawal %d: %v", withdrawal.ID, err)
			}
		}
	}
}

func (s *WithdrawalService) processWithdrawal(withdrawal *types.Withdrawal) error {
	// Update status to processing
	if err := s.db.UpdateWithdrawalStatus(withdrawal.ID, "processing", ""); err != nil {
		return err
	}

	var txHash string
	var err error

	if withdrawal.TokenSymbol == "BNB" {
		txHash, err = s.withdrawBNB(withdrawal)
	} else if withdrawal.TokenSymbol == "USDT" {
		txHash, err = s.withdrawUSDT(withdrawal)
	} else {
		err = fmt.Errorf("unsupported token symbol: %s", withdrawal.TokenSymbol)
	}

	if err != nil {
		s.db.UpdateWithdrawalStatus(withdrawal.ID, "failed", "")
		return err
	}

	// Update with transaction hash
	if err := s.db.UpdateWithdrawalStatus(withdrawal.ID, "processing", txHash); err != nil {
		return err
	}

	// Monitor transaction
	go s.monitorTransaction(txHash, withdrawal)

	return nil
}

func (s *WithdrawalService) nonceAndGasPrice() (uint64, *big.Int, error) {
	nonce, err := s.client.PendingNonceAt(context.Background(), s.wallet.From)
	if err != nil {
		return 0, nil, err
	}
	gasPrice, err := s.client.SuggestGasPrice(context.Background())
	if err != nil {
		return 0, nil, err
	}
	return nonce, gasPrice, nil
}

func (s *WithdrawalService) withdrawBNB(withdrawal *types.Withdrawal) (string, error) {
	nonce, gasPrice, err := s.nonceAndGasPrice()
	if err != nil {
		return "", err
	}

	tx := ethtypes.NewTransaction(
		nonce,
		common.HexToAddress(withdrawal.ToAddress),
		withdrawal.Amount,
		21000,
		gasPrice,
		nil,
	)

	signedTx, err := s.wallet.Signer(s.wallet.From, tx)
	if err != nil {
		return "", err
	}

	if err := s.client.SendTransaction(context.Background(), signedTx); err != nil {
		return "", err
	}

	return signedTx.Hash().Hex(), nil
}

func (s *WithdrawalService) withdrawUSDT(withdrawal *types.Withdrawal) (string, error) {
	nonce, gasPrice, err := s.nonceAndGasPrice()
	if err != nil {
		return "", err
	}

	data, err := encodeTransferCall(withdrawal.ToAddress, withdrawal.Amount)
	if err != nil {
		return "", err
	}

	tx := ethtypes.NewTransaction(
		nonce,
		s.usdtAddress,
		big.NewInt(0),
		100000,
		gasPrice,
		data,
	)

	signedTx, err := s.wallet.Signer(s.wallet.From, tx)
	if err != nil {
		return "", err
	}

	if err := s.client.SendTransaction(context.Background(), signedTx); err != nil {
		return "", err
	}

	return signedTx.Hash().Hex(), nil
}

func (s *WithdrawalService) monitorTransaction(txHash string, withdrawal *types.Withdrawal) {
	// Wait for transaction to be mined
	receipt, err := bind.WaitMinedHash(context.Background(), s.client, common.HexToHash(txHash))
	if err != nil {
		log.Printf("Error waiting for transaction %s: %v", txHash, err)
		s.db.UpdateWithdrawalStatus(withdrawal.ID, "failed", txHash)
		return
	}

	if receipt.Status == 1 {
		s.db.UpdateWithdrawalStatus(withdrawal.ID, "success", txHash)
		log.Printf("Withdrawal %d succeeded with tx %s", withdrawal.ID, txHash)
	} else {
		s.db.UpdateWithdrawalStatus(withdrawal.ID, "failed", txHash)
		log.Printf("Withdrawal %d failed with tx %s", withdrawal.ID, txHash)
		// TODO: Handle failed transaction (refund user, etc.)
	}
}

const erc20TransferABI = `[{"constant":false,"inputs":[{"name":"_to","type":"address"},{"name":"_value","type":"uint256"}],"name":"transfer","outputs":[{"name":"","type":"bool"}],"payable":false,"stateMutability":"nonpayable","type":"function"}]`

func encodeTransferCall(toAddress string, amount *big.Int) ([]byte, error) {
	parsed, err := abi.JSON(strings.NewReader(erc20TransferABI))
	if err != nil {
		return nil, err
	}
	return parsed.Pack("transfer", common.HexToAddress(toAddress), amount)
}
