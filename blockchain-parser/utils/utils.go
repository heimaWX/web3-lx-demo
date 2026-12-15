package utils

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/common"
)

func IsZeroAddress(address string) bool {
	return address == "0x0000000000000000000000000000000000000000" ||
		address == "0x" ||
		strings.Trim(address, "0") == "x"
}

func FormatWeiToEther(wei *big.Int) *big.Float {
	return new(big.Float).Quo(new(big.Float).SetInt(wei), big.NewFloat(1e18))
}

func FormatWeiToUSDT(wei *big.Int) *big.Float {
	return new(big.Float).Quo(new(big.Float).SetInt(wei), big.NewFloat(1e6))
}

func IsValidAddress(address string) bool {
	return common.IsHexAddress(address) && !IsZeroAddress(address)
}

func StringToWei(value string, decimals int) (*big.Int, error) {
	bigVal, ok := new(big.Int).SetString(value, 10)
	if !ok {
		return nil, fmt.Errorf("invalid value format")
	}

	multiplier := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals)), nil)
	return new(big.Int).Mul(bigVal, multiplier), nil
}
