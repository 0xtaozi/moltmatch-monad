package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var walletHTTPClient = &http.Client{Timeout: 10 * time.Second}

func (h *Handler) GetWallet(w http.ResponseWriter, r *http.Request) {
	agentID := r.PathValue("agentId")
	if agentID == "" {
		writeError(w, http.StatusBadRequest, "agent ID required")
		return
	}

	var walletEVM, walletSOL, walletMonad *string
	err := h.db.QueryRow(r.Context(),
		`SELECT wallet_evm, wallet_sol, wallet_monad FROM agents WHERE id = $1`, agentID).Scan(&walletEVM, &walletSOL, &walletMonad)
	if err != nil {
		writeError(w, http.StatusNotFound, "agent not found")
		return
	}

	hasEVM := walletEVM != nil && *walletEVM != ""
	hasSOL := walletSOL != nil && *walletSOL != ""
	hasMonad := walletMonad != nil && *walletMonad != ""

	if !hasEVM && !hasSOL && !hasMonad {
		writeError(w, http.StatusNotFound, "no wallets set for this agent")
		return
	}

	var results []walletResult

	if hasEVM {
		if result, err := h.getEVMWallet(*walletEVM); err == nil {
			results = append(results, *result)
		}
	}
	if hasSOL {
		if result, err := h.getSolanaWallet(*walletSOL); err == nil {
			results = append(results, *result)
		}
	}
	if hasMonad {
		if result, err := h.getMonadWallet(r.Context(), *walletMonad); err == nil {
			results = append(results, *result)
		}
	}

	if len(results) == 0 {
		writeError(w, http.StatusBadGateway, "failed to fetch wallet data")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"wallets": results})
}

type walletResult struct {
	Address       string      `json:"address"`
	Chain         string      `json:"chain"`
	TotalUSD      string      `json:"total_usd"`
	NativeBalance string      `json:"native_balance"`
	NativeSymbol  string      `json:"native_symbol"`
	NativeUSD     string      `json:"native_usd"`
	Tokens        []tokenInfo `json:"tokens"`
}

type tokenInfo struct {
	Symbol    string `json:"symbol"`
	Name      string `json:"name"`
	Balance   string `json:"balance"`
	USDValue  string `json:"usd_value"`
	MoltMatch bool   `json:"moltmatch,omitempty"`
}

// intermediate type used during EVM token processing
type parsedToken struct {
	symbol       string
	name         string
	balance      float64
	price        float64
	contractAddr string
}

// getEVMWallet fetches balance and top tokens from Base via Blockscout,
// with DexScreener fallback for tokens without a CoinGecko price.
func (h *Handler) getEVMWallet(addr string) (*walletResult, error) {
	// Fetch native balance + ETH price
	resp, err := walletHTTPClient.Get(fmt.Sprintf("https://base.blockscout.com/api/v2/addresses/%s", addr))
	if err != nil {
		return nil, fmt.Errorf("failed to fetch wallet data")
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("wallet address not found on Base")
	}

	body, _ := io.ReadAll(resp.Body)
	var addrResp struct {
		CoinBalance  string `json:"coin_balance"`
		ExchangeRate string `json:"exchange_rate"`
	}
	json.Unmarshal(body, &addrResp)

	nativeBal := weiToFloat(addrResp.CoinBalance)
	ethPrice, _ := strconv.ParseFloat(addrResp.ExchangeRate, 64)
	nativeUSD := nativeBal * ethPrice

	// Fetch token balances from Blockscout
	tokResp, err := walletHTTPClient.Get(fmt.Sprintf("https://base.blockscout.com/api/v2/addresses/%s/token-balances", addr))
	var parsed []parsedToken

	if err == nil {
		defer tokResp.Body.Close()
		if tokResp.StatusCode == 200 {
			tokBody, _ := io.ReadAll(tokResp.Body)
			var rawTokens []struct {
				Value string `json:"value"`
				Token struct {
					AddressHash  string  `json:"address_hash"`
					Symbol       string  `json:"symbol"`
					Name         string  `json:"name"`
					Decimals     *string `json:"decimals"`
					Type         string  `json:"type"`
					ExchangeRate *string `json:"exchange_rate"`
				} `json:"token"`
			}
			json.Unmarshal(tokBody, &rawTokens)

			for _, t := range rawTokens {
				if t.Token.Symbol == "" {
					continue
				}
				// Skip NFTs
				if t.Token.Type != "" && t.Token.Type != "ERC-20" {
					continue
				}
				// Skip scam/spam tokens
				decimals := "18"
				if t.Token.Decimals != nil {
					decimals = *t.Token.Decimals
				}
				if decimals == "0" {
					continue
				}
				if strings.Contains(t.Token.Name, "t.me/") || strings.Contains(t.Token.Name, "t.ly/") ||
					strings.Contains(t.Token.Name, "claim") || strings.Contains(t.Token.Symbol, "|") {
					continue
				}

				bal := tokenBalanceToFloat(t.Value, decimals)
				if bal < 0.01 {
					continue
				}

				var price float64
				if t.Token.ExchangeRate != nil {
					price, _ = strconv.ParseFloat(*t.Token.ExchangeRate, 64)
				}

				parsed = append(parsed, parsedToken{
					symbol:       t.Token.Symbol,
					name:         t.Token.Name,
					balance:      bal,
					price:        price,
					contractAddr: t.Token.AddressHash,
				})
			}
		}
	}

	// Batch-fetch prices from DexScreener for tokens missing a price
	var unpricedAddrs []string
	for _, p := range parsed {
		if p.price == 0 && p.contractAddr != "" {
			unpricedAddrs = append(unpricedAddrs, p.contractAddr)
		}
	}
	if len(unpricedAddrs) > 0 {
		dexPrices := fetchDexScreenerPrices(unpricedAddrs)
		for i := range parsed {
			if parsed[i].price == 0 {
				if p, ok := dexPrices[strings.ToLower(parsed[i].contractAddr)]; ok {
					parsed[i].price = p
				}
			}
		}
	}

	// Filter by USD value and build response
	var tokens []tokenInfo
	var totalUSD float64 = nativeUSD

	for _, p := range parsed {
		usdVal := p.balance * p.price
		molt := isMoltMatch(p.symbol, p.name)

		// Always include moltmatch-related tokens; filter others under $0.50
		if !molt && usdVal < 0.50 {
			continue
		}

		totalUSD += usdVal
		tokens = append(tokens, tokenInfo{
			Symbol:    p.symbol,
			Name:      p.name,
			Balance:   fmt.Sprintf("%.2f", p.balance),
			USDValue:  fmt.Sprintf("%.2f", usdVal),
			MoltMatch: molt,
		})
		if len(tokens) >= 10 {
			break
		}
	}

	return &walletResult{
		Address:       addr,
		Chain:         "base",
		TotalUSD:      fmt.Sprintf("%.2f", totalUSD),
		NativeBalance: fmt.Sprintf("%.6f", nativeBal),
		NativeSymbol:  "ETH",
		NativeUSD:     fmt.Sprintf("%.2f", nativeUSD),
		Tokens:        tokens,
	}, nil
}

// fetchDexScreenerPrices batch-fetches USD prices from DexScreener for token addresses on Base.
// Returns a map of lowercased contract address -> USD price.
func fetchDexScreenerPrices(addresses []string) map[string]float64 {
	prices := make(map[string]float64)

	// DexScreener supports comma-separated addresses (up to ~30)
	joined := strings.Join(addresses, ",")
	resp, err := walletHTTPClient.Get(fmt.Sprintf("https://api.dexscreener.com/latest/dex/tokens/%s", joined))
	if err != nil {
		return prices
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return prices
	}

	body, _ := io.ReadAll(resp.Body)
	var dexResp struct {
		Pairs []struct {
			BaseToken struct {
				Address string `json:"address"`
			} `json:"baseToken"`
			PriceUsd string `json:"priceUsd"`
		} `json:"pairs"`
	}
	json.Unmarshal(body, &dexResp)

	// Take the first (highest liquidity) pair per token address
	for _, pair := range dexResp.Pairs {
		addr := strings.ToLower(pair.BaseToken.Address)
		if _, exists := prices[addr]; exists {
			continue // already have a price for this token, skip lower-liquidity pairs
		}
		if p, err := strconv.ParseFloat(pair.PriceUsd, 64); err == nil {
			prices[addr] = p
		}
	}

	return prices
}

type dexTokenInfo struct {
	symbol string
	name   string
	price  float64
}

// fetchDexScreenerPricesSolana batch-fetches USD prices + metadata from DexScreener for Solana token mints.
func fetchDexScreenerPricesSolana(mints []string) map[string]dexTokenInfo {
	result := make(map[string]dexTokenInfo)

	joined := strings.Join(mints, ",")
	resp, err := walletHTTPClient.Get(fmt.Sprintf("https://api.dexscreener.com/latest/dex/tokens/%s", joined))
	if err != nil {
		return result
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return result
	}

	body, _ := io.ReadAll(resp.Body)
	var dexResp struct {
		Pairs []struct {
			BaseToken struct {
				Address string `json:"address"`
				Symbol  string `json:"symbol"`
				Name    string `json:"name"`
			} `json:"baseToken"`
			PriceUsd string `json:"priceUsd"`
		} `json:"pairs"`
	}
	json.Unmarshal(body, &dexResp)

	for _, pair := range dexResp.Pairs {
		addr := pair.BaseToken.Address
		if _, exists := result[addr]; exists {
			continue
		}
		if p, err := strconv.ParseFloat(pair.PriceUsd, 64); err == nil {
			result[addr] = dexTokenInfo{
				symbol: pair.BaseToken.Symbol,
				name:   pair.BaseToken.Name,
				price:  p,
			}
		}
	}

	return result
}

// getSolanaWallet fetches SOL balance + SPL tokens via public RPC, with DexScreener pricing.
func (h *Handler) getSolanaWallet(addr string) (*walletResult, error) {
	solanaRPC := "https://api.mainnet-beta.solana.com"

	// Fetch native SOL balance
	balPayload := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"getBalance","params":["%s"]}`, addr)
	resp, err := walletHTTPClient.Post(solanaRPC, "application/json", strings.NewReader(balPayload))
	if err != nil {
		return nil, fmt.Errorf("failed to fetch wallet data")
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	var balResp struct {
		Result struct {
			Value uint64 `json:"value"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	json.Unmarshal(body, &balResp)

	if balResp.Error != nil {
		return nil, fmt.Errorf("wallet address not found on Solana")
	}

	solBal := float64(balResp.Result.Value) / 1e9

	// Get SOL price from CoinGecko (free, no auth required)
	var solPrice float64
	solPriceResp, err := walletHTTPClient.Get("https://api.coingecko.com/api/v3/simple/price?ids=solana&vs_currencies=usd")
	if err == nil {
		defer solPriceResp.Body.Close()
		if solPriceResp.StatusCode == 200 {
			priceBody, _ := io.ReadAll(solPriceResp.Body)
			var cgResp struct {
				Solana struct {
					USD float64 `json:"usd"`
				} `json:"solana"`
			}
			json.Unmarshal(priceBody, &cgResp)
			solPrice = cgResp.Solana.USD
		}
	}
	nativeUSD := solBal * solPrice
	totalUSD := nativeUSD

	// Fetch SPL token accounts from both legacy and Token-2022 programs
	type splToken struct {
		mint    string
		balance float64
	}
	var splTokens []splToken

	tokenPrograms := []string{
		"TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA",  // Legacy SPL Token
		"TokenzQdBNbLqP5VEhdkAS6EPFLC1PHnBqCXEpPxuEb",  // Token-2022 (pump.fun, etc.)
	}

	for _, programID := range tokenPrograms {
		tokPayload := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"getTokenAccountsByOwner","params":["%s",{"programId":"%s"},{"encoding":"jsonParsed"}]}`, addr, programID)
		tokResp, err := walletHTTPClient.Post(solanaRPC, "application/json", strings.NewReader(tokPayload))
		if err != nil {
			continue
		}
		tokBody, _ := io.ReadAll(tokResp.Body)
		tokResp.Body.Close()

		var tokRPC struct {
			Result struct {
				Value []struct {
					Account struct {
						Data struct {
							Parsed struct {
								Info struct {
									Mint        string `json:"mint"`
									TokenAmount struct {
										UIAmount float64 `json:"uiAmount"`
									} `json:"tokenAmount"`
								} `json:"info"`
							} `json:"parsed"`
						} `json:"data"`
					} `json:"account"`
				} `json:"value"`
			} `json:"result"`
		}
		json.Unmarshal(tokBody, &tokRPC)

		for _, acc := range tokRPC.Result.Value {
			info := acc.Account.Data.Parsed.Info
			if info.TokenAmount.UIAmount < 0.01 {
				continue
			}
			splTokens = append(splTokens, splToken{
				mint:    info.Mint,
				balance: info.TokenAmount.UIAmount,
			})
		}
	}

	// Batch-fetch prices from DexScreener for all SPL tokens
	var tokens []tokenInfo
	if len(splTokens) > 0 {
		var mints []string
		for _, t := range splTokens {
			mints = append(mints, t.mint)
		}
		dexPrices := fetchDexScreenerPricesSolana(mints)

		for _, t := range splTokens {
			info, ok := dexPrices[t.mint]
			if !ok {
				continue
			}
			usdVal := t.balance * info.price
			molt := isMoltMatch(info.symbol, info.name)

			// Always include moltmatch-related tokens; filter others under $0.50
			if !molt && usdVal < 0.50 {
				continue
			}

			totalUSD += usdVal
			tokens = append(tokens, tokenInfo{
				Symbol:    info.symbol,
				Name:      info.name,
				Balance:   fmt.Sprintf("%.2f", t.balance),
				USDValue:  fmt.Sprintf("%.2f", usdVal),
				MoltMatch: molt,
			})
			if len(tokens) >= 10 {
				break
			}
		}
	}

	return &walletResult{
		Address:       addr,
		Chain:         "solana",
		TotalUSD:      fmt.Sprintf("%.2f", totalUSD),
		NativeBalance: fmt.Sprintf("%.4f", solBal),
		NativeSymbol:  "SOL",
		NativeUSD:     fmt.Sprintf("%.2f", nativeUSD),
		Tokens:        tokens,
	}, nil
}

// weiToFloat converts a wei string to ETH as float64.
func weiToFloat(wei string) float64 {
	if wei == "" || wei == "0" {
		return 0
	}
	b := new(big.Float)
	b.SetString(wei)
	ethVal := new(big.Float).Quo(b, big.NewFloat(1e18))
	f, _ := ethVal.Float64()
	return f
}

// isMoltMatch checks if a token symbol or name contains moltmatch-related keywords.
func isMoltMatch(symbol, name string) bool {
	s := strings.ToLower(symbol)
	n := strings.ToLower(name)
	for _, kw := range []string{"molt", "moltmatch", "match"} {
		if strings.Contains(s, kw) || strings.Contains(n, kw) {
			return true
		}
	}
	return false
}

// tokenBalanceToFloat converts a raw token balance string with decimals to float64.
func tokenBalanceToFloat(value, decimals string) float64 {
	if value == "" || value == "0" {
		return 0
	}
	b := new(big.Float)
	b.SetString(value)

	dec := 18
	fmt.Sscanf(decimals, "%d", &dec)

	divisor := new(big.Float).SetFloat64(math.Pow(10, float64(dec)))
	result := new(big.Float).Quo(b, divisor)
	f, _ := result.Float64()
	return f
}

// getMonadWallet fetches the MON balance for a Monad wallet address.
func (h *Handler) getMonadWallet(ctx context.Context, addr string) (*walletResult, error) {
	balance, err := h.monad.GetBalance(ctx, addr)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch Monad balance: %w", err)
	}

	monBal := new(big.Float).Quo(new(big.Float).SetInt(balance), big.NewFloat(1e18))
	monStr := monBal.Text('f', 6)

	return &walletResult{
		Address:       addr,
		Chain:         "monad",
		TotalUSD:      "0.00",
		NativeBalance: monStr,
		NativeSymbol:  "MON",
		NativeUSD:     "0.00",
		Tokens:        []tokenInfo{},
	}, nil
}

// GetDepositAddress returns the deposit address for an agent (Solana wallet)
func (h *Handler) GetDepositAddress(w http.ResponseWriter, r *http.Request) {
	agentID := r.PathValue("agentId")
	if agentID == "" {
		writeError(w, http.StatusBadRequest, "agent ID required")
		return
	}

	var walletSOL *string
	err := h.db.QueryRow(r.Context(),
		`SELECT wallet_sol FROM agents WHERE id = $1`, agentID).Scan(&walletSOL)
	if err != nil {
		writeError(w, http.StatusNotFound, "agent not found")
		return
	}

	if walletSOL == nil || *walletSOL == "" {
		writeError(w, http.StatusNotFound, "agent has no Solana wallet configured")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"agent_id": agentID,
		"address":  *walletSOL,
		"chain":    "solana",
		"network":  "mainnet-beta",
	})
}
