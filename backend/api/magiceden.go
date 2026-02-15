package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

type MagicEdenClient struct {
	baseURL    string
	httpClient *http.Client
}

type MECollectionStats struct {
	Symbol     string  `json:"symbol"`
	FloorPrice float64 `json:"floorPrice"` // lamports
	ListedCount int    `json:"listedCount"`
}

type METokenInfo struct {
	MintAddress    string `json:"mintAddress"`
	Collection     string `json:"collection"`
	CollectionName string `json:"collectionName"`
	Name           string `json:"name"`
}

func NewMagicEdenClient() *MagicEdenClient {
	return &MagicEdenClient{
		baseURL: "https://api-mainnet.magiceden.dev/v2",
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

// GetTokenInfo fetches NFT metadata from ME, returning the ME collection symbol.
func (c *MagicEdenClient) GetTokenInfo(ctx context.Context, mint string) (*METokenInfo, error) {
	url := fmt.Sprintf("%s/tokens/%s", c.baseURL, mint)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ME API status %d", resp.StatusCode)
	}

	var info METokenInfo
	if err := json.Unmarshal(body, &info); err != nil {
		return nil, err
	}
	if info.Collection == "" {
		return nil, fmt.Errorf("no collection found")
	}
	return &info, nil
}

// GetCollectionFloorPrice returns the floor price in SOL for a ME collection symbol.
func (c *MagicEdenClient) GetCollectionFloorPrice(ctx context.Context, symbol string) (float64, error) {
	url := fmt.Sprintf("%s/collections/%s/stats", c.baseURL, symbol)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return 0, err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("ME API status %d", resp.StatusCode)
	}

	var stats MECollectionStats
	if err := json.Unmarshal(body, &stats); err != nil {
		return 0, err
	}
	if stats.FloorPrice <= 0 {
		return 0, nil
	}
	return stats.FloorPrice / 1e9, nil // lamports → SOL
}

// EnrichNFTsWithFloorPrices looks up ME floor prices for each NFT's collection.
// Groups by collection address, does one ME lookup per collection to stay under rate limits.
func (c *MagicEdenClient) EnrichNFTsWithFloorPrices(ctx context.Context, nfts []HeliusNFT) {
	if len(nfts) == 0 {
		return
	}

	// Group NFTs by collection address, pick one mint per collection
	type collInfo struct {
		representativeMint string
		meSymbol           string
		floorSOL           float64
	}
	collections := map[string]*collInfo{}
	for i := range nfts {
		addr := nfts[i].CollectionAddress
		if addr == "" {
			continue
		}
		if _, ok := collections[addr]; !ok {
			collections[addr] = &collInfo{representativeMint: nfts[i].Mint}
		}
	}

	// Step 1: For each unique collection, get ME symbol via one NFT mint
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 2) // 2 concurrent requests (matching 2 QPS rate limit)

	for addr, info := range collections {
		wg.Add(1)
		go func(addr string, info *collInfo) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			tokenInfo, err := c.GetTokenInfo(ctx, info.representativeMint)
			if err != nil || tokenInfo.Collection == "" {
				return
			}
			mu.Lock()
			info.meSymbol = tokenInfo.Collection
			mu.Unlock()
		}(addr, info)
	}
	wg.Wait()

	// Step 2: For each ME symbol, get floor price
	seen := map[string]bool{}
	for _, info := range collections {
		if info.meSymbol == "" || seen[info.meSymbol] {
			continue
		}
		seen[info.meSymbol] = true
		wg.Add(1)
		go func(info *collInfo) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			floor, err := c.GetCollectionFloorPrice(ctx, info.meSymbol)
			if err != nil {
				return
			}
			mu.Lock()
			info.floorSOL = floor
			mu.Unlock()
		}(info)
	}
	wg.Wait()

	// Step 3: Apply floor prices back to NFTs
	for i := range nfts {
		addr := nfts[i].CollectionAddress
		if info, ok := collections[addr]; ok && info.floorSOL > 0 {
			nfts[i].FloorPriceSOL = info.floorSOL
		}
	}
}
