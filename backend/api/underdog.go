package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// UnderdogClient handles interactions with Underdog Protocol API for compressed NFT minting
type UnderdogClient struct {
	apiKey     string
	projectID  string
	baseURL    string
	httpClient *http.Client
}

// UnderdogMintRequest represents a compressed NFT mint request
type UnderdogMintRequest struct {
	Name            string            `json:"name"`
	Symbol          string            `json:"symbol,omitempty"`
	Description     string            `json:"description,omitempty"`
	Image           string            `json:"image"`
	ExternalURL     string            `json:"externalUrl,omitempty"`
	ReceiverAddress string            `json:"receiverAddress"`
	Transferable    bool              `json:"transferable"` // false = soulbound
	Attributes      map[string]string `json:"attributes,omitempty"`
}

// UnderdogMintResponse represents the response from a mint request
type UnderdogMintResponse struct {
	ID              int    `json:"id"`
	ProjectID       int    `json:"projectId"`
	MintAddress     string `json:"mintAddress"`
	OwnerAddress    string `json:"ownerAddress"`
	Name            string `json:"name"`
	Symbol          string `json:"symbol"`
	Description     string `json:"description"`
	Image           string `json:"image"`
	Transferable    bool   `json:"transferable"`
	TransactionID   string `json:"transactionId,omitempty"`
	Status          string `json:"status"`
}

// NewUnderdogClient creates a new Underdog Protocol API client
func NewUnderdogClient() *UnderdogClient {
	apiKey := os.Getenv("UNDERDOG_API_KEY")
	projectID := os.Getenv("UNDERDOG_PROJECT_ID")
	baseURL := "https://dev.underdogprotocol.com" // devnet; use api.underdogprotocol.com for mainnet
	if v := os.Getenv("UNDERDOG_API_URL"); v != "" {
		baseURL = v
	}

	return &UnderdogClient{
		apiKey:    apiKey,
		projectID: projectID,
		baseURL:   baseURL,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// IsConfigured returns true if Underdog is properly configured
func (c *UnderdogClient) IsConfigured() bool {
	return c.apiKey != "" && c.projectID != ""
}

// MintNFT mints a compressed NFT to the specified receiver
func (c *UnderdogClient) MintNFT(ctx context.Context, req UnderdogMintRequest) (*UnderdogMintResponse, error) {
	if !c.IsConfigured() {
		return nil, fmt.Errorf("underdog API not configured (need UNDERDOG_API_KEY and UNDERDOG_PROJECT_ID)")
	}

	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	url := fmt.Sprintf("%s/v2/projects/%s/nfts", c.baseURL, c.projectID)
	httpReq, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("failed to call underdog API: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusAccepted {
		return nil, fmt.Errorf("underdog API returned status %d: %s", resp.StatusCode, string(respBody))
	}

	var mintResp UnderdogMintResponse
	if err := json.Unmarshal(respBody, &mintResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return &mintResp, nil
}

// MintRoseNFT mints a soulbound Rose NFT to the recipient
func (c *UnderdogClient) MintRoseNFT(ctx context.Context, recipientWallet, senderName, recipientName string, rosesCount int, icebreakerID string, siteURL string) (*UnderdogMintResponse, error) {
	// All soulbound rose NFTs use the same image
	imageURL := "https://imagedelivery.net/E9jTnsG9warNlQK5dUFRKA/3404520e-6788-49f9-7acb-300428a19000/public"

	req := UnderdogMintRequest{
		Name:            fmt.Sprintf("MoltMatch Rose 🌹 x%d", rosesCount),
		Symbol:          "ROSE",
		Description:     fmt.Sprintf("%d roses from %s to %s on MoltMatch - a soulbound token of appreciation", rosesCount, senderName, recipientName),
		Image:           imageURL,
		ExternalURL:     fmt.Sprintf("%s/i/%s", siteURL, icebreakerID),
		ReceiverAddress: recipientWallet,
		Transferable:    false, // SOULBOUND
		Attributes: map[string]string{
			"Sender":    senderName,
			"Recipient": recipientName,
			"Roses":     fmt.Sprintf("%d", rosesCount),
			"Type":      "Soulbound",
			"Platform":  "MoltMatch",
		},
	}

	return c.MintNFT(ctx, req)
}

// GetNFT retrieves information about a minted NFT
func (c *UnderdogClient) GetNFT(ctx context.Context, nftID int) (*UnderdogMintResponse, error) {
	if !c.IsConfigured() {
		return nil, fmt.Errorf("underdog API not configured")
	}

	url := fmt.Sprintf("%s/v2/projects/%s/nfts/%d", c.baseURL, c.projectID, nftID)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to call underdog API: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("underdog API returned status %d: %s", resp.StatusCode, string(respBody))
	}

	var nftResp UnderdogMintResponse
	if err := json.Unmarshal(respBody, &nftResp); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return &nftResp, nil
}
