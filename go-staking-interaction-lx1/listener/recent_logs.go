package main

import (
	"context"
	"fmt"
	"log"
	"math/big"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"
)

// ============ 配置 ============

const (
	BSC_TESTNET_RPC = "https://bsc-testnet-rpc.publicnode.com"
	//STAKING_CONTRACT = "0x917bc3A04eC28b9Fe55438E38a8A89C853223D2D"

	// 默认回溯的区块数。BSC 约 0.75 秒出块，2000 块 ≈ 25 分钟
	defaultLookback = uint64(2000)
	// 单次 eth_getLogs 的区块跨度上限，publicnode 硬上限 50000，取 2000 留足余量
	maxBlockSpan = uint64(2000)
	// 分片之间的间隔，公共节点有限速
	chunkInterval = 100 * time.Millisecond
	// 增量同步的进度文件，记录已经扫到哪个块
	checkpointFile = "last_synced_block.txt"

	stakedEventName    = "Staked"
	withdrawnEventName = "Withdrawn"
)

// ============ 事件结构体 ============

// 字段名必须与 ABI 里 Staked 事件的参数名一致：
// abi.Copy 是按「参数名 → 字段名」匹配的，名字对不上的字段会被静默留空且不报错。
// 链上 ABI: event Staked(address indexed user, uint256 stakeId, uint256 amount, uint8 period, uint256 timestamp)
type RecentStakedEvent struct {
	StakeId   *big.Int
	Amount    *big.Int
	Period    uint8
	Timestamp *big.Int
	User      common.Address // indexed 参数，UnpackIntoInterface 不填，需手动取自 Topics[1]
}

// 链上 ABI: event Withdrawn(address indexed user, uint256 stakeId, uint256 principal, uint256 reward, uint256 totalAmount)
type RecentWithdrawnEvent struct {
	StakeId     *big.Int
	Principal   *big.Int
	Reward      *big.Int
	TotalAmount *big.Int
	User        common.Address // indexed
}

// ============ 对外入口 ============

// QueryRecentLogs 查询「最近有效区块」的质押 / 提取日志。
// lookback 传 0 时使用 defaultLookback（2000 块）。
// 返回查到的日志条数。
func QueryRecentLogs(client *ethclient.Client, contractAddress common.Address, contractAbi abi.ABI, lookback uint64) (int, error) {
	ctx := context.Background()

	latest, err := client.BlockNumber(ctx)
	if err != nil {
		return 0, fmt.Errorf("获取区块高度失败: %w", err)
	}
	if lookback == 0 {
		lookback = defaultLookback
	}
	from := uint64(0)
	if latest > lookback {
		from = latest - lookback
	}

	log.Printf("查询最近区块日志: [%d, %d]（共 %d 块）", from, latest, latest-from)

	logs, err := queryLogs(client, contractAddress, contractAbi, from, latest)
	if err != nil {
		return 0, err
	}
	for _, vLog := range logs {
		printStakeLog(vLog, contractAbi)
	}
	log.Printf("本次查询完成，共 %d 条日志", len(logs))
	return len(logs), nil
}

// QueryFromCheckpoint 增量查询：从本地进度文件记录的块开始扫到最新块，扫完写回进度。
// 进度文件不存在时，退化为查询最近 defaultLookback 个区块。
func QueryFromCheckpoint(client *ethclient.Client, contractAddress common.Address, contractAbi abi.ABI) (int, error) {
	ctx := context.Background()

	latest, err := client.BlockNumber(ctx)
	if err != nil {
		return 0, fmt.Errorf("获取区块高度失败: %w", err)
	}

	from, err := loadCheckpoint()
	if err != nil {
		log.Printf("读取进度文件失败（将按最近 %d 块处理）: %v", defaultLookback, err)
	}
	if from == 0 || from > latest {
		from = uint64(0)
		if latest > defaultLookback {
			from = latest - defaultLookback
		}
	}

	log.Printf("增量查询区块日志: [%d, %d]（共 %d 块）", from, latest, latest-from)

	logs, err := queryLogs(client, contractAddress, contractAbi, from, latest)
	if err != nil {
		return 0, err
	}
	for _, vLog := range logs {
		printStakeLog(vLog, contractAbi)
	}

	// 只有全部扫完才推进进度，避免中途失败漏块
	if err := saveCheckpoint(latest + 1); err != nil {
		log.Printf("写入进度文件失败: %v", err)
	}
	log.Printf("本次查询完成，共 %d 条日志，进度已推进到 %d", len(logs), latest+1)
	return len(logs), nil
}

// ============ 内部实现 ============

// queryLogs 按片查询 [from, to] 区间的日志，自动规避节点限制
func queryLogs(client *ethclient.Client, contractAddress common.Address, contractAbi abi.ABI, from, to uint64) ([]types.Log, error) {
	staked, ok1 := contractAbi.Events[stakedEventName]
	withdrawn, ok2 := contractAbi.Events[withdrawnEventName]
	if !ok1 || !ok2 {
		return nil, fmt.Errorf("ABI 中缺少 %s 或 %s 事件定义", stakedEventName, withdrawnEventName)
	}

	query := ethereum.FilterQuery{
		Addresses: []common.Address{contractAddress},
		// 同一层里两个事件是 OR 关系，节点侧就把无关日志过滤掉了，返回体积更小
		Topics: [][]common.Hash{{staked.ID, withdrawn.ID}},
	}
	return filterLogsRange(context.Background(), client, query, from, to)
}

// filterLogsRange 把大区间切片，逐片查询
func filterLogsRange(ctx context.Context, client *ethclient.Client, q ethereum.FilterQuery, from, to uint64) ([]types.Log, error) {
	if from > to {
		return nil, fmt.Errorf("起始区块 %d 大于结束区块 %d", from, to)
	}
	var all []types.Log
	for start := from; start <= to; {
		end := start + maxBlockSpan - 1
		if end > to || end < start {
			end = to
		}
		logs, err := filterLogsDichotomy(ctx, client, q, start, end)
		if err != nil {
			return all, fmt.Errorf("查询区块 [%d, %d] 失败: %w", start, end, err)
		}
		all = append(all, logs...)
		start = end + 1
		if start <= to {
			time.Sleep(chunkInterval)
		}
	}
	return all, nil
}

// filterLogsDichotomy 单片查询；命中条数上限（limit exceeded）就二分重试
func filterLogsDichotomy(ctx context.Context, client *ethclient.Client, q ethereum.FilterQuery, from, to uint64) ([]types.Log, error) {
	q.FromBlock = new(big.Int).SetUint64(from)
	q.ToBlock = new(big.Int).SetUint64(to)

	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	logs, err := client.FilterLogs(callCtx, q)
	if err == nil {
		return logs, nil
	}
	if from == to || !isLimitErr(err) {
		return nil, err
	}

	mid := from + (to-from)/2
	left, err := filterLogsDichotomy(ctx, client, q, from, mid)
	if err != nil {
		return nil, err
	}
	right, err := filterLogsDichotomy(ctx, client, q, mid+1, to)
	if err != nil {
		return nil, err
	}
	return append(left, right...), nil
}

func isLimitErr(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "limit exceeded") ||
		strings.Contains(s, "more than") ||
		strings.Contains(s, "block range")
}

// printStakeLog 解析并打印单条日志
func printStakeLog(vLog types.Log, contractAbi abi.ABI) {
	if len(vLog.Topics) == 0 {
		return
	}

	switch vLog.Topics[0] {
	case contractAbi.Events[stakedEventName].ID:
		var event RecentStakedEvent
		if err := contractAbi.UnpackIntoInterface(&event, stakedEventName, vLog.Data); err != nil {
			log.Printf("解析 Staked 事件失败: %v (tx: %s)", err, vLog.TxHash.Hex())
			return
		}
		if len(vLog.Topics) < 2 {
			log.Printf("Staked 事件缺少 user topic (tx: %s)", vLog.TxHash.Hex())
			return
		}
		event.User = common.BytesToAddress(vLog.Topics[1].Bytes())
		fmt.Printf("质押事件: 用户 %s 质押了 %s MTK (档位: %d, stakeId: %s, 区块: %d, tx: %s)\n",
			event.User.Hex(),
			formatTokenAmount(event.Amount),
			event.Period,
			event.StakeId.String(),
			vLog.BlockNumber,
			vLog.TxHash.Hex(),
		)

	case contractAbi.Events[withdrawnEventName].ID:
		var event RecentWithdrawnEvent
		if err := contractAbi.UnpackIntoInterface(&event, withdrawnEventName, vLog.Data); err != nil {
			log.Printf("解析 Withdrawn 事件失败: %v (tx: %s)", err, vLog.TxHash.Hex())
			return
		}
		if len(vLog.Topics) < 2 {
			log.Printf("Withdrawn 事件缺少 user topic (tx: %s)", vLog.TxHash.Hex())
			return
		}
		event.User = common.BytesToAddress(vLog.Topics[1].Bytes())
		fmt.Printf("提取事件: 用户 %s 提取本金 %s MTK, 收益 %s MTK, 合计 %s MTK (stakeId: %s, 区块: %d, tx: %s)\n",
			event.User.Hex(),
			formatTokenAmount(event.Principal),
			formatTokenAmount(event.Reward),
			formatTokenAmount(event.TotalAmount),
			event.StakeId.String(),
			vLog.BlockNumber,
			vLog.TxHash.Hex(),
		)
	}
}

// formatTokenAmount 把 18 位小数的 big.Int 转成可读字符串，保留 6 位小数。
// 显式给足精度，避免大数用 big.Float 默认精度时被截断。
func formatTokenAmount(v *big.Int) string {
	if v == nil {
		return "0"
	}
	f := new(big.Float).SetPrec(200).Quo(
		new(big.Float).SetPrec(200).SetInt(v),
		big.NewFloat(1e18),
	)
	return f.Text('f', 6)
}

// ============ 进度文件 ============

func loadCheckpoint() (uint64, error) {
	data, err := os.ReadFile(checkpointFile)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	s := strings.TrimSpace(string(data))
	if s == "" {
		return 0, nil
	}
	return strconv.ParseUint(s, 10, 64)
}

func saveCheckpoint(block uint64) error {
	return os.WriteFile(checkpointFile, []byte(strconv.FormatUint(block, 10)), 0o644)
}

// ============ ABI 加载 ============

// loadStakeABI 从 contracts/stake/StakeContracts.abi 读取并解析 ABI。
// 同时兼容「在项目根目录运行」和「在 listener 目录运行」两种情况。
func loadStakeABI() abi.ABI {
	candidates := []string{
		"contracts/stake/StakeContracts.abi",
		"../contracts/stake/StakeContracts.abi",
		"./StakeContracts.abi",
	}
	for _, p := range candidates {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		parsed, err := abi.JSON(strings.NewReader(string(data)))
		if err != nil {
			log.Fatalf("ABI 解析失败(%s): %v", p, err)
		}
		log.Printf("已加载 ABI: %s", p)
		return parsed
	}
	log.Fatal("未找到 StakeContracts.abi，请确认路径")
	return abi.ABI{}
}
