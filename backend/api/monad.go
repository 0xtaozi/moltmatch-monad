package api

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

// MonadClient handles direct Monad RPC calls for NFT minting and balance display.
// Wallet custody and USDC payments are handled by Circle Programmable Wallets.
type MonadClient struct {
	rpcURL        string
	chainID       *big.Int
	masterKey     *ecdsa.PrivateKey
	masterAddress common.Address
	httpClient    *http.Client
}

func NewMonadClient() *MonadClient {
	rpcURL := "https://rpc.monad.xyz"
	if v := os.Getenv("MONAD_RPC_URL"); v != "" {
		rpcURL = v
	}

	chainID := big.NewInt(143) // mainnet default
	if v := os.Getenv("MONAD_CHAIN_ID"); v != "" {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			chainID = big.NewInt(id)
		}
	}

	c := &MonadClient{
		rpcURL:     rpcURL,
		chainID:    chainID,
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}

	if keyHex := os.Getenv("MONAD_MASTER_PRIVATE_KEY"); keyHex != "" {
		keyHex = strings.TrimPrefix(keyHex, "0x")
		if key, err := crypto.HexToECDSA(keyHex); err == nil {
			c.masterKey = key
			c.masterAddress = crypto.PubkeyToAddress(key.PublicKey)
			log.Printf("Monad master wallet: %s", c.masterAddress.Hex())
		} else {
			log.Printf("WARN: invalid MONAD_MASTER_PRIVATE_KEY: %v", err)
		}
	}

	return c
}

func (c *MonadClient) HasMasterWallet() bool {
	return c.masterKey != nil
}

// rpcCall makes a JSON-RPC 2.0 call to the Monad RPC endpoint.
func (c *MonadClient) rpcCall(ctx context.Context, method string, params []any) (json.RawMessage, error) {
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	})

	req, err := http.NewRequestWithContext(ctx, "POST", c.rpcURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("RPC call failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)

	var rpcResp struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(respBody, &rpcResp); err != nil {
		return nil, fmt.Errorf("invalid RPC response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, fmt.Errorf("RPC error %d: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}

	return rpcResp.Result, nil
}

// GetBalance returns the MON balance in wei.
func (c *MonadClient) GetBalance(ctx context.Context, address string) (*big.Int, error) {
	result, err := c.rpcCall(ctx, "eth_getBalance", []any{address, "latest"})
	if err != nil {
		return nil, err
	}

	var hexBalance string
	if err := json.Unmarshal(result, &hexBalance); err != nil {
		return nil, fmt.Errorf("invalid balance response: %w", err)
	}

	balance := new(big.Int)
	hexBalance = strings.TrimPrefix(hexBalance, "0x")
	balance.SetString(hexBalance, 16)
	return balance, nil
}

// GetNonce returns the transaction count for an address.
func (c *MonadClient) GetNonce(ctx context.Context, address string) (uint64, error) {
	result, err := c.rpcCall(ctx, "eth_getTransactionCount", []any{address, "latest"})
	if err != nil {
		return 0, err
	}

	var hexNonce string
	if err := json.Unmarshal(result, &hexNonce); err != nil {
		return 0, fmt.Errorf("invalid nonce response: %w", err)
	}

	hexNonce = strings.TrimPrefix(hexNonce, "0x")
	nonce, err := strconv.ParseUint(hexNonce, 16, 64)
	if err != nil {
		return 0, err
	}
	return nonce, nil
}

// GetGasPrice returns the current gas price.
func (c *MonadClient) GetGasPrice(ctx context.Context) (*big.Int, error) {
	result, err := c.rpcCall(ctx, "eth_gasPrice", []any{})
	if err != nil {
		return nil, err
	}

	var hexPrice string
	if err := json.Unmarshal(result, &hexPrice); err != nil {
		return nil, fmt.Errorf("invalid gas price response: %w", err)
	}

	price := new(big.Int)
	hexPrice = strings.TrimPrefix(hexPrice, "0x")
	price.SetString(hexPrice, 16)
	return price, nil
}

// SendContractTx sends a transaction to a contract address with the given data.
// Signed by the master wallet (used for NFT minting).
func (c *MonadClient) SendContractTx(ctx context.Context, contractAddr common.Address, data []byte, gasLimit uint64) (string, error) {
	if c.masterKey == nil {
		return "", fmt.Errorf("master wallet not configured")
	}

	nonce, err := c.GetNonce(ctx, c.masterAddress.Hex())
	if err != nil {
		return "", fmt.Errorf("failed to get nonce: %w", err)
	}

	gasPrice, err := c.GetGasPrice(ctx)
	if err != nil {
		return "", fmt.Errorf("failed to get gas price: %w", err)
	}

	tx := types.NewTx(&types.LegacyTx{
		Nonce:    nonce,
		GasPrice: gasPrice,
		Gas:      gasLimit,
		To:       &contractAddr,
		Value:    big.NewInt(0),
		Data:     data,
	})

	signer := types.NewEIP155Signer(c.chainID)
	signedTx, err := types.SignTx(tx, signer, c.masterKey)
	if err != nil {
		return "", fmt.Errorf("failed to sign transaction: %w", err)
	}

	rawTxBytes, err := signedTx.MarshalBinary()
	if err != nil {
		return "", fmt.Errorf("failed to encode transaction: %w", err)
	}

	rawTxHex := "0x" + hex.EncodeToString(rawTxBytes)
	result, err := c.rpcCall(ctx, "eth_sendRawTransaction", []any{rawTxHex})
	if err != nil {
		return "", fmt.Errorf("failed to send transaction: %w", err)
	}

	var txHash string
	if err := json.Unmarshal(result, &txHash); err != nil {
		return "", fmt.Errorf("invalid tx hash response: %w", err)
	}

	return txHash, nil
}
