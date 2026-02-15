package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"time"
)

type HeliusClient struct {
	apiKey     string
	baseURL    string
	rpcURL     string
	httpClient *http.Client
}

type HeliusBalance struct {
	Mint          string  `json:"mint"`
	Symbol        string  `json:"symbol"`
	Name          string  `json:"name"`
	Balance       float64 `json:"balance"`
	PricePerToken float64 `json:"pricePerToken"`
	USDValue      float64 `json:"usdValue"`
	LogoURI       string  `json:"logoUri"`
	TokenProgram  string  `json:"tokenProgram"`
}

type HeliusNFT struct {
	Mint              string  `json:"mint"`
	Name              string  `json:"name"`
	ImageURI          string  `json:"imageUri"`
	CollectionName    string  `json:"collectionName"`
	CollectionAddress string  `json:"collectionAddress"`
	Compressed        bool    `json:"compressed"`
	FloorPriceSOL     float64 `json:"floorPriceSol,omitempty"`
}

type HeliusBalancesResponse struct {
	NativeBalance struct {
		Lamports    int64   `json:"lamports"`
		PricePerSOL float64 `json:"price_per_sol"`
		TotalPrice  float64 `json:"total_price"`
	} `json:"nativeBalance"`
	Tokens []HeliusBalance `json:"tokens"`
	NFTs   []HeliusNFT     `json:"nfts"`
}

type HeliusNativeTransfer struct {
	FromAddress string  `json:"fromUserAccount"`
	ToAddress   string  `json:"toUserAccount"`
	Amount      float64 `json:"amount"`
}

type HeliusTokenTransfer struct {
	FromAddress string  `json:"fromUserAccount"`
	ToAddress   string  `json:"toUserAccount"`
	Mint        string  `json:"mint"`
	TokenAmount float64 `json:"tokenAmount"`
}

type HeliusTransaction struct {
	Signature       string                `json:"signature"`
	Timestamp       int64                 `json:"timestamp"`
	Type            string                `json:"type"`
	Source          string                `json:"source"`
	Description     string                `json:"description"`
	NativeTransfers []HeliusNativeTransfer `json:"nativeTransfers"`
	TokenTransfers  []HeliusTokenTransfer  `json:"tokenTransfers"`
}

func NewHeliusClient() *HeliusClient {
	baseURL := "https://api.helius.xyz"
	if v := os.Getenv("HELIUS_API_URL"); v != "" {
		baseURL = v
	}
	rpcURL := "https://mainnet.helius-rpc.com"
	if v := os.Getenv("HELIUS_RPC_URL"); v != "" {
		rpcURL = v
	}

	return &HeliusClient{
		apiKey:  os.Getenv("HELIUS_API_KEY"),
		baseURL: baseURL,
		rpcURL:  rpcURL,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

func (c *HeliusClient) IsConfigured() bool {
	return c.apiKey != ""
}

func (c *HeliusClient) RPCEndpoint() string {
	if c.apiKey != "" {
		return fmt.Sprintf("%s/?api-key=%s", c.rpcURL, c.apiKey)
	}
	return c.rpcURL
}

func (c *HeliusClient) GetBalances(ctx context.Context, address string) (*HeliusBalancesResponse, error) {
	if !c.IsConfigured() {
		return nil, fmt.Errorf("helius API key not configured")
	}

	result := &HeliusBalancesResponse{}

	// DAS API searchAssets for fungible tokens + native balance
	rpcEndpoint := fmt.Sprintf("%s/?api-key=%s", c.rpcURL, c.apiKey)

	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      "fungible",
		"method":  "searchAssets",
		"params": map[string]any{
			"ownerAddress": address,
			"tokenType":    "fungible",
			"displayOptions": map[string]any{
				"showNativeBalance": true,
			},
		},
	}

	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", rpcEndpoint, bytes.NewReader(payloadBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to call helius DAS API: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("helius DAS API returned status %d: %s", resp.StatusCode, string(body))
	}

	var dasResp dasSearchAssetsResponse
	if err := json.Unmarshal(body, &dasResp); err != nil {
		return nil, fmt.Errorf("failed to parse DAS response: %w", err)
	}
	if dasResp.Error != nil {
		return nil, fmt.Errorf("DAS API error %d: %s", dasResp.Error.Code, dasResp.Error.Message)
	}

	// Map native balance (DAS returns nested struct with price info)
	result.NativeBalance.Lamports = dasResp.Result.NativeBalance.Lamports
	result.NativeBalance.PricePerSOL = dasResp.Result.NativeBalance.PricePerSOL
	result.NativeBalance.TotalPrice = dasResp.Result.NativeBalance.TotalPrice

	// Map fungible tokens
	for _, item := range dasResp.Result.Items {
		bal := float64(item.TokenInfo.Balance)
		if item.TokenInfo.Decimals > 0 {
			bal = bal / math.Pow(10, float64(item.TokenInfo.Decimals))
		}
		result.Tokens = append(result.Tokens, HeliusBalance{
			Mint:          item.ID,
			Symbol:        item.Content.Metadata.Symbol,
			Name:          item.Content.Metadata.Name,
			Balance:       bal,
			PricePerToken: item.TokenInfo.PriceInfo.PricePerToken,
			USDValue:      item.TokenInfo.PriceInfo.TotalPrice,
			LogoURI:       item.Content.Links.Image,
			TokenProgram:  item.TokenInfo.TokenProgram,
		})
	}

	// Best-effort: fetch NFT count via separate DAS call
	nfts, _ := c.getNFTCount(ctx, address, rpcEndpoint)
	result.NFTs = nfts

	return result, nil
}

// DAS API response types for searchAssets
type dasSearchAssetsResponse struct {
	Result struct {
		Total int `json:"total"`
		Items []struct {
			ID      string `json:"id"`
			Content struct {
				Metadata struct {
					Name   string `json:"name"`
					Symbol string `json:"symbol"`
				} `json:"metadata"`
				Links struct {
					Image string `json:"image"`
				} `json:"links"`
			} `json:"content"`
			TokenInfo struct {
				Balance   int64 `json:"balance"`
				Decimals  int   `json:"decimals"`
				PriceInfo struct {
					PricePerToken float64 `json:"price_per_token"`
					TotalPrice    float64 `json:"total_price"`
					Currency      string  `json:"currency"`
				} `json:"price_info"`
				TokenProgram string `json:"token_program"`
			} `json:"token_info"`
		} `json:"items"`
		NativeBalance struct {
			Lamports    int64   `json:"lamports"`
			PricePerSOL float64 `json:"price_per_sol"`
			TotalPrice  float64 `json:"total_price"`
		} `json:"nativeBalance"`
	} `json:"result"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (c *HeliusClient) getNFTCount(ctx context.Context, address, rpcEndpoint string) ([]HeliusNFT, error) {
	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      "nfts",
		"method":  "searchAssets",
		"params": map[string]any{
			"ownerAddress": address,
			"tokenType":    "nonFungible",
			"displayOptions": map[string]any{
				"showCollectionMetadata": true,
			},
			"limit": 100,
		},
	}

	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, "POST", rpcEndpoint, bytes.NewReader(payloadBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}

	var nftResp struct {
		Result struct {
			Total int `json:"total"`
			Items []struct {
				ID      string `json:"id"`
				Content struct {
					Metadata struct {
						Name string `json:"name"`
					} `json:"metadata"`
					Links struct {
						Image string `json:"image"`
					} `json:"links"`
				} `json:"content"`
				Grouping []struct {
					GroupKey           string `json:"group_key"`
					GroupValue         string `json:"group_value"`
					CollectionMetadata struct {
						Name  string `json:"name"`
						Image string `json:"image"`
					} `json:"collection_metadata"`
				} `json:"grouping"`
				Compression struct {
					Compressed bool `json:"compressed"`
				} `json:"compression"`
				Royalty struct {
					BasisPoints int `json:"basis_points"`
				} `json:"royalty"`
			} `json:"items"`
		} `json:"result"`
	}

	if err := json.Unmarshal(body, &nftResp); err != nil {
		return nil, err
	}

	nfts := make([]HeliusNFT, 0, len(nftResp.Result.Items))
	for _, item := range nftResp.Result.Items {
		name := item.Content.Metadata.Name
		imageURI := item.Content.Links.Image

		// Skip NFTs with no image
		if imageURI == "" {
			continue
		}

		// Spam filter: skip if name contains spam keywords
		if isSpamNFT(name) {
			continue
		}

		// Compressed NFTs with zero royalties are almost always spam airdrops
		if item.Compression.Compressed && item.Royalty.BasisPoints == 0 {
			continue
		}

		nft := HeliusNFT{
			Mint:       item.ID,
			Name:       name,
			ImageURI:   imageURI,
			Compressed: item.Compression.Compressed,
		}
		for _, g := range item.Grouping {
			if g.GroupKey == "collection" {
				nft.CollectionAddress = g.GroupValue
				nft.CollectionName = g.CollectionMetadata.Name
			}
		}

		// Compressed NFTs must belong to a collection with real metadata to pass
		if item.Compression.Compressed {
			if nft.CollectionAddress == "" || nft.CollectionName == "" {
				continue
			}
			// Collection name itself might be spammy
			if isSpamNFT(nft.CollectionName) {
				continue
			}
		}

		nfts = append(nfts, nft)
	}

	return nfts, nil
}

var nftSpamKeywords = []string{
	"gift", "airdrop", "drop", "ticket", "reward", "free", "box",
	"claim", "mine ", "voucher", "coupon", "pass #", "token ticket",
	"refund", "5000 to", "1000 to", "early #", "to 50000",
}

func isSpamNFT(name string) bool {
	if name == "" {
		return true
	}
	trimmed := strings.TrimSpace(name)
	// Very short or single-char names
	if len(trimmed) <= 2 {
		return true
	}
	// Names with control characters (non-printable)
	for _, c := range trimmed {
		if c < 32 {
			return true
		}
	}
	lower := strings.ToLower(trimmed)
	// Names starting with $ are almost always spam tokens
	if strings.HasPrefix(trimmed, "$") {
		return true
	}
	// Names starting with ! or emoji spam indicators
	if strings.HasPrefix(trimmed, "!") || strings.HasPrefix(trimmed, "✅") {
		return true
	}
	// Check spam keywords
	for _, kw := range nftSpamKeywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	// Names that are just random hex/base58 gibberish (no spaces, mostly alphanumeric, > 8 chars)
	if len(trimmed) > 8 && !strings.Contains(trimmed, " ") {
		alphaCount := 0
		for _, c := range trimmed {
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
				alphaCount++
			}
		}
		if float64(alphaCount)/float64(len(trimmed)) > 0.85 {
			return true
		}
	}
	// Names that are just "#87" or single-word fakes like "PENGU#33"
	// But NOT legit multi-word collections like "SMB Gen3 #8287" or "DePunk #3849"
	if strings.Contains(trimmed, "#") {
		parts := strings.SplitN(trimmed, "#", 2)
		if len(parts) == 2 {
			numPart := strings.TrimSpace(parts[1])
			isAllDigits := len(numPart) > 0
			for _, c := range numPart {
				if c < '0' || c > '9' {
					isAllDigits = false
					break
				}
			}
			wordPart := strings.TrimSpace(parts[0])
			// Only flag as spam if: just "#number" (empty word) or very short single-word + number
			if isAllDigits && (len(wordPart) == 0 || (len(wordPart) <= 5 && !strings.Contains(wordPart, " "))) {
				return true
			}
		}
	}
	return false
}

func (c *HeliusClient) GetTransactionHistory(ctx context.Context, address string, limit int) ([]HeliusTransaction, error) {
	if !c.IsConfigured() {
		return nil, fmt.Errorf("helius API key not configured")
	}

	if limit <= 0 || limit > 100 {
		limit = 50
	}

	url := fmt.Sprintf("%s/v0/addresses/%s/transactions?api-key=%s&limit=%d", c.baseURL, address, c.apiKey, limit)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to call helius API: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("helius API returned status %d: %s", resp.StatusCode, string(body))
	}

	var txs []HeliusTransaction
	if err := json.Unmarshal(body, &txs); err != nil {
		return nil, fmt.Errorf("failed to parse transactions response: %w", err)
	}

	return txs, nil
}
