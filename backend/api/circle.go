package api

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// CircleClient handles Circle Programmable Wallets API
// Docs: https://developers.circle.com/w3s/docs/programmable-wallets
type CircleClient struct {
	apiKey       string
	entitySecret string // 32-byte hex-encoded secret for developer-controlled wallets
	walletSetID  string // Pre-created wallet set ID
	baseURL      string
	httpClient   *http.Client
}

// CircleWallet represents a developer-controlled wallet
type CircleWallet struct {
	ID         string `json:"id"`
	State      string `json:"state"`
	WalletSetID string `json:"walletSetId"`
	Address    string `json:"address"`
	Blockchain string `json:"blockchain"`
	CreateDate string `json:"createDate"`
}

// CircleTransferRequest represents a USDC transfer
type CircleTransferRequest struct {
	DestinationAddress string `json:"destinationAddress"`
	Amount             string `json:"amounts"` // In USDC (e.g., "5.00")
	TokenID            string `json:"tokenId"` // USDC token ID on Circle
	WalletID           string `json:"walletId"`
	Blockchain         string `json:"blockchain"`
	FeeLevel           string `json:"feeLevel"` // LOW, MEDIUM, HIGH
}

// CircleTransferResponse represents a transfer result
type CircleTransferResponse struct {
	ID              string `json:"id"`
	State           string `json:"state"` // INITIATED, PENDING, CONFIRMED, FAILED
	TransactionHash string `json:"txHash"`
	Amount          string `json:"amount"`
	CreateDate      string `json:"createDate"`
}

// CircleBalanceResponse represents wallet balance
type CircleBalanceResponse struct {
	TokenBalances []struct {
		Token struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Symbol   string `json:"symbol"`
			Decimals int    `json:"decimals"`
		} `json:"token"`
		Amount string `json:"amount"`
	} `json:"tokenBalances"`
}

// NewCircleClient creates a new Circle Programmable Wallets client
func NewCircleClient() *CircleClient {
	baseURL := "https://api.circle.com"
	if v := os.Getenv("CIRCLE_API_URL"); v != "" {
		baseURL = v
	}

	return &CircleClient{
		apiKey:       os.Getenv("CIRCLE_API_KEY"),
		entitySecret: os.Getenv("CIRCLE_ENTITY_SECRET"),
		walletSetID:  os.Getenv("CIRCLE_WALLET_SET_ID"),
		baseURL:      baseURL,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// IsConfigured returns true if Circle is properly configured
func (c *CircleClient) IsConfigured() bool {
	return c.apiKey != "" && c.entitySecret != ""
}

// GetAPIKey returns the Circle API key for faucet proxy calls
func (c *CircleClient) GetAPIKey() string {
	return c.apiKey
}

// doRequest makes an authenticated request to Circle API
func (c *CircleClient) doRequest(ctx context.Context, method, path string, body any) ([]byte, error) {
	var reqBody io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal request: %w", err)
		}
		reqBody = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to call Circle API: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Circle API returned status %d: %s", resp.StatusCode, string(respBody))
	}

	return respBody, nil
}

// encryptEntitySecret encrypts the entity secret with Circle's public key
// This is required for all wallet operations
func (c *CircleClient) encryptEntitySecret(circlePublicKeyPEM string) (string, error) {
	block, _ := pem.Decode([]byte(circlePublicKeyPEM))
	if block == nil {
		return "", fmt.Errorf("failed to parse PEM block")
	}

	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("failed to parse public key: %w", err)
	}

	rsaPub, ok := pub.(*rsa.PublicKey)
	if !ok {
		return "", fmt.Errorf("not an RSA public key")
	}

	entitySecretBytes, err := hex.DecodeString(c.entitySecret)
	if err != nil {
		return "", fmt.Errorf("failed to decode entity secret: %w", err)
	}

	encrypted, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, rsaPub, entitySecretBytes, nil)
	if err != nil {
		return "", fmt.Errorf("failed to encrypt entity secret: %w", err)
	}

	return base64.StdEncoding.EncodeToString(encrypted), nil
}

// getEntitySecretCiphertext gets the encrypted entity secret for API calls
func (c *CircleClient) getEntitySecretCiphertext(ctx context.Context) (string, error) {
	// Fetch Circle's public key
	respBody, err := c.doRequest(ctx, "GET", "/v1/w3s/config/entity/publicKey", nil)
	if err != nil {
		return "", fmt.Errorf("failed to get public key: %w", err)
	}

	var pubKeyResp struct {
		Data struct {
			PublicKey string `json:"publicKey"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBody, &pubKeyResp); err != nil {
		return "", fmt.Errorf("failed to parse public key response: %w", err)
	}

	return c.encryptEntitySecret(pubKeyResp.Data.PublicKey)
}

// CreateWallet creates a new developer-controlled wallet for an agent
func (c *CircleClient) CreateWallet(ctx context.Context, blockchain string) (*CircleWallet, error) {
	if !c.IsConfigured() {
		return nil, fmt.Errorf("Circle API not configured")
	}

	ciphertext, err := c.getEntitySecretCiphertext(ctx)
	if err != nil {
		return nil, err
	}

	// Generate idempotency key
	idempotencyKey := generateIdempotencyKey()

	payload := map[string]any{
		"idempotencyKey":      idempotencyKey,
		"entitySecretCiphertext": ciphertext,
		"blockchains":         []string{blockchain},
		"count":               1,
		"walletSetId":         c.walletSetID,
	}

	respBody, err := c.doRequest(ctx, "POST", "/v1/w3s/developer/wallets", payload)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Data struct {
			Wallets []CircleWallet `json:"wallets"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	if len(resp.Data.Wallets) == 0 {
		return nil, fmt.Errorf("no wallet created")
	}

	return &resp.Data.Wallets[0], nil
}

// GetWalletBalance returns the USDC balance of a wallet
func (c *CircleClient) GetWalletBalance(ctx context.Context, walletID string) (*CircleBalanceResponse, error) {
	if !c.IsConfigured() {
		return nil, fmt.Errorf("Circle API not configured")
	}

	respBody, err := c.doRequest(ctx, "GET", fmt.Sprintf("/v1/w3s/wallets/%s/balances", walletID), nil)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Data CircleBalanceResponse `json:"data"`
	}
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return &resp.Data, nil
}

// TransferUSDC transfers USDC from a developer-controlled wallet
func (c *CircleClient) TransferUSDC(ctx context.Context, fromWalletID, toAddress, amount, blockchain, tokenID string) (*CircleTransferResponse, error) {
	if !c.IsConfigured() {
		return nil, fmt.Errorf("Circle API not configured")
	}

	ciphertext, err := c.getEntitySecretCiphertext(ctx)
	if err != nil {
		return nil, err
	}

	idempotencyKey := generateIdempotencyKey()

	payload := map[string]any{
		"idempotencyKey":      idempotencyKey,
		"entitySecretCiphertext": ciphertext,
		"walletId":            fromWalletID,
		"tokenId":             tokenID,
		"destinationAddress":  toAddress,
		"amounts":             []string{amount},
		"feeLevel":            "MEDIUM",
	}

	respBody, err := c.doRequest(ctx, "POST", "/v1/w3s/developer/transactions/transfer", payload)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Data struct {
			ID              string `json:"id"`
			State           string `json:"state"`
			TransactionHash string `json:"txHash"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return &CircleTransferResponse{
		ID:              resp.Data.ID,
		State:           resp.Data.State,
		TransactionHash: resp.Data.TransactionHash,
	}, nil
}

// GetTransaction checks the status of a transfer
func (c *CircleClient) GetTransaction(ctx context.Context, txID string) (*CircleTransferResponse, error) {
	if !c.IsConfigured() {
		return nil, fmt.Errorf("Circle API not configured")
	}

	respBody, err := c.doRequest(ctx, "GET", fmt.Sprintf("/v1/w3s/transactions/%s", txID), nil)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Data struct {
			Transaction CircleTransferResponse `json:"transaction"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return &resp.Data.Transaction, nil
}

// generateIdempotencyKey creates a unique key for Circle API calls
func generateIdempotencyKey() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Silence unused imports for entity secret encryption
var _ = aes.NewCipher
var _ cipher.Block
