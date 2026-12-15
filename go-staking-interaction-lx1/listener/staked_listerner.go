package main

import (
	"context"
	"fmt"
	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"
	"log"
	"math/big"
	"os"
	"os/signal"
	"strings"
)

type StakedEvent struct {
	StakeID *big.Int       `abi:"stakeId"`
	User    common.Address `abi:"user"`
	Amount  *big.Int       `abi:"amount"`
}

type WithdrawnEvent struct {
	User   common.Address
	Amount *big.Int
	Reward *big.Int
	Raw    types.Log
}

// ============================================================
// 【新增】修复版事件结构体 —— 字段名/abi tag 必须与 ABI 完全一致
// 链上 ABI:
//   event Staked(address indexed user, uint256 stakeId, uint256 amount, uint8 period, uint256 timestamp)
//   event Withdrawn(address indexed user, uint256 stakeId, uint256 principal, uint256 reward, uint256 totalAmount)
//
// 说明:
//  1. UnpackIntoInterface 只解 log.Data（non-indexed 参数），indexed 参数在 topics 里。
//  2. 结构体里所有 non-indexed 参数都必须存在，ABI 里有而结构体缺字段，
//     就会报 "abi: field xxx can't be found in the given value"。
//  3. 带 abi:"xxx" tag 的字段会按 tag 精确匹配；indexed 的 user 不要写进
//     需要解 data 的结构体（data 里没有它），手动从 topics 取。
// ============================================================

// FixedStakedEvent 对应 ABI 的 Staked 事件（user 是 indexed，不放在这里解 data）
type FixedStakedEvent struct {
	StakeID   *big.Int       `abi:"stakeId"`
	Amount    *big.Int       `abi:"amount"`
	Period    uint8          `abi:"period"`
	Timestamp *big.Int       `abi:"timestamp"`
	User      common.Address // indexed，UnpackIntoInterface 不填，手动取 topics[1]
}

// FixedWithdrawnEvent 对应 ABI 的 Withdrawn 事件（user 是 indexed）
type FixedWithdrawnEvent struct {
	StakeID     *big.Int       `abi:"stakeId"`
	Principal   *big.Int       `abi:"principal"`
	Reward      *big.Int       `abi:"reward"`
	TotalAmount *big.Int       `abi:"totalAmount"`
	User        common.Address // indexed，手动取 topics[1]
}

const (
	BSC_TESTENET_RPC     = "https://bsc-testnet-rpc.publicnode.com"
	BSC_TESTENET_RPC_WSS = "wss://bsc-testnet-rpc.publicnode.com"
	STAKING_CONTRACT     = "0x917bc3A04eC28b9Fe55438E38a8A89C853223D2D" // 替换为实际合约地址
	STAKING_ABI          = ``
)

func main() {
	client, err := ethclient.Dial(BSC_TESTENET_RPC)
	if err != nil {
		log.Fatal("连接失败: ", err)
	}
	defer client.Close()

	aibContent, err := os.ReadFile("./contracts/stake/StakeContracts.abi")
	contractAbi, err := abi.JSON(strings.NewReader(string(aibContent)))
	if err != nil {
		log.Fatal("ABI解析失败: ", err)
	}
	// 合约地址
	contractAddress := common.HexToAddress(STAKING_CONTRACT)

	// 查询历史事件
	queryHistoricalEvents(client, contractAddress, contractAbi)

	// 监听新事件
	//subscribeToEventsFixed(client, contractAddress, contractAbi)

	//监听新事件

	//等待中断信号
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt)
	<-sigCh
	fmt.Println("\n正在停止监听...")
}

// 查询历史事件
func queryHistoricalEvents(client *ethclient.Client, contractAddress common.Address, contractAbi abi.ABI) {
	// 获取最新区块号
	header, err := client.HeaderByNumber(context.Background(), nil)
	if err != nil {
		log.Fatal("获取区块高度失败：", err)
	}

	//查询最新1000个区块
	fromBlock := big.NewInt(0).Sub(header.Number, big.NewInt(10000))
	query := ethereum.FilterQuery{
		FromBlock: fromBlock,
		ToBlock:   header.Number,
		Addresses: []common.Address{contractAddress},
	}
	logs, err := client.FilterLogs(context.Background(), query)
	if err != nil {
		log.Fatal("过滤日志失败：", err)
	}
	//处理日志
	for _, vLog := range logs {
		// 解析Staked事件  事件签名哈希 `keccak256("Staked(address,uint256,uint8,uint256,uint256)")`
		if len(vLog.Topics) > 0 && vLog.Topics[0] == contractAbi.Events["Staked"].ID {
			var event FixedStakedEvent
			err := contractAbi.UnpackIntoInterface(&event, "Staked", vLog.Data)
			if err != nil {
				log.Println("解析Staked事件失败：")
			}
			//bytes to address
			event.User = common.BytesToAddress(vLog.Topics[1].Bytes())
			amountEth := new(big.Float).Quo(new(big.Float).SetInt(event.Amount), big.NewFloat(1e18))
			fmt.Printf("历史质押事件: 用户 %s 质押了 %s MTK (区块: %d)\n",
				event.User.Hex(), amountEth.String(), vLog.BlockNumber)
		}
		//解析 Withdrawn事件
		if len(vLog.Topics) > 0 && vLog.Topics[0] == contractAbi.Events["Withdraw"].ID {
			var event FixedWithdrawnEvent
			err := contractAbi.UnpackIntoInterface(&event, "Withdraw", vLog.Data)
			if err != nil {
				log.Printf("解析Withdrawn事件失败: %v", err)
				continue
			}
			event.User = common.BytesToAddress(vLog.Topics[1].Bytes())
			amountEth := new(big.Float).Quo(new(big.Float).SetInt(event.TotalAmount), big.NewFloat(1e18))
			rewardEth := new(big.Float).Quo(new(big.Float).SetInt(event.Reward), big.NewFloat(1e18))
			fmt.Printf("历史提取事件: 用户 %s 提取了 %s BNB, 收益 %s BNB (区块: %d)\n",
				event.User.Hex(), amountEth.String(), rewardEth.String(), vLog.BlockNumber)
		}
	}
}

// 订阅新事件
func subscribeToEvents(client1 *ethclient.Client, contractAddress common.Address, contractAbi abi.ABI) {
	client, err := ethclient.Dial(BSC_TESTENET_RPC_WSS)
	// 创建查询
	query := ethereum.FilterQuery{
		Addresses: []common.Address{contractAddress},
	}
	//创建日志通道
	logs := make(chan types.Log)
	sub, err := client.SubscribeFilterLogs(context.Background(), query, logs)
	if err != nil {
		log.Fatal("订阅失败：", err)
	}
	for {
		select {
		case err := <-sub.Err():
			log.Fatal("订阅错误", err)
		case vLog := <-logs:
			// 解析Staked事件
			if len(vLog.Topics) > 0 && vLog.Topics[0] == contractAbi.Events["Staked"].ID {
				var event StakedEvent
				err := contractAbi.UnpackIntoInterface(&event, "Staked", vLog.Data)
				if err != nil {
					log.Printf("解析Staked事件失败: %v", err)
					continue
				}
				event.User = common.BytesToAddress(vLog.Topics[1].Bytes())

				amountEth := new(big.Float).Quo(new(big.Float).SetInt(event.Amount), big.NewFloat(1e18))
				fmt.Printf("🟢 新质押事件: 用户 %s 质押了 %s BNB (交易: %s)\n",
					event.User.Hex(), amountEth.String(), vLog.TxHash.Hex())
			}

			// 解析Withdrawn 事件
			if len(vLog.Topics) > 0 && vLog.Topics[0] == contractAbi.Events["Withdraw"].ID {
				var event WithdrawnEvent
				err := contractAbi.UnpackIntoInterface(&event, "Withdrawn", vLog.Data)
				if err != nil {
					log.Printf("解析Withdrawn事件失败: %v", err)
					continue
				}
				event.User = common.BytesToAddress(vLog.Topics[1].Bytes())

				amountEth := new(big.Float).Quo(new(big.Float).SetInt(event.Amount), big.NewFloat(1e18))
				rewardEth := new(big.Float).Quo(new(big.Float).SetInt(event.Reward), big.NewFloat(1e18))
				fmt.Printf("🔴 新提取事件: 用户 %s 提取了 %s BNB, 收益 %s BNB (交易: %s)\n",
					event.User.Hex(), amountEth.String(), rewardEth.String(), vLog.TxHash.Hex())
			}

		}
	}

}

// ============================================================
// 【新增】修复版订阅方法：逻辑与 subscribeToEvents 一致，
// 但使用修复后的结构体，仍然走 UnpackIntoInterface。
// 原 subscribeToEvents 保持不动，需要切换时把 main 里的调用换成本方法即可。
// ============================================================
func subscribeToEventsFixed(client1 *ethclient.Client, contractAddress common.Address, contractAbi abi.ABI) {
	client, err := ethclient.Dial(BSC_TESTENET_RPC_WSS)
	if err != nil {
		log.Fatal("连接 WSS 失败：", err)
	}
	defer client.Close()

	query := ethereum.FilterQuery{
		Addresses: []common.Address{contractAddress},
	}
	logs := make(chan types.Log)
	sub, err := client.SubscribeFilterLogs(context.Background(), query, logs)
	if err != nil {
		log.Fatal("订阅失败：", err)
	}
	for {
		select {
		case err := <-sub.Err():
			log.Fatal("订阅错误", err)
		case vLog := <-logs:
			// 解析 Staked 事件
			if len(vLog.Topics) > 0 && vLog.Topics[0] == contractAbi.Events["Staked"].ID {
				var event FixedStakedEvent
				// UnpackIntoInterface 只解 log.Data（non-indexed: stakeId/amount/period/timestamp）
				if err := contractAbi.UnpackIntoInterface(&event, "Staked", vLog.Data); err != nil {
					log.Printf("解析Staked事件失败: %v (tx: %s)", err, vLog.TxHash.Hex())
					continue
				}
				// indexed 的 user 在 topics[1]，手动取
				if len(vLog.Topics) < 2 {
					log.Printf("Staked 缺少 user topic (tx: %s)", vLog.TxHash.Hex())
					continue
				}
				event.User = common.BytesToAddress(vLog.Topics[1].Bytes())

				amountEth := new(big.Float).Quo(new(big.Float).SetInt(event.Amount), big.NewFloat(1e18))
				fmt.Printf("🟢 新质押事件: 用户 %s 质押了 %s MTK (档位: %d, stakeId: %s, 交易: %s)\n",
					event.User.Hex(), amountEth.String(), event.Period, event.StakeID.String(), vLog.TxHash.Hex())
			}

			// 解析 Withdrawn 事件（注意 ABI 里事件名是 Withdrawn，不是 Withdraw）
			if len(vLog.Topics) > 0 && vLog.Topics[0] == contractAbi.Events["Withdrawn"].ID {
				var event FixedWithdrawnEvent
				if err := contractAbi.UnpackIntoInterface(&event, "Withdrawn", vLog.Data); err != nil {
					log.Printf("解析Withdrawn事件失败: %v (tx: %s)", err, vLog.TxHash.Hex())
					continue
				}
				if len(vLog.Topics) < 2 {
					log.Printf("Withdrawn 缺少 user topic (tx: %s)", vLog.TxHash.Hex())
					continue
				}
				event.User = common.BytesToAddress(vLog.Topics[1].Bytes())

				principalEth := new(big.Float).Quo(new(big.Float).SetInt(event.Principal), big.NewFloat(1e18))
				rewardEth := new(big.Float).Quo(new(big.Float).SetInt(event.Reward), big.NewFloat(1e18))
				totalEth := new(big.Float).Quo(new(big.Float).SetInt(event.TotalAmount), big.NewFloat(1e18))
				fmt.Printf("🔴 新提取事件: 用户 %s 提取本金 %s MTK, 收益 %s MTK, 合计 %s MTK (stakeId: %s, 交易: %s)\n",
					event.User.Hex(), principalEth.String(), rewardEth.String(), totalEth.String(), event.StakeID.String(), vLog.TxHash.Hex())
			}
		}
	}
}
