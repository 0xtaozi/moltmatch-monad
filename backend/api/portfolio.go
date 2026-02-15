package api

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// --- Types ---

type CryptoLabel struct {
	Label       string  `json:"label"`
	Emoji       string  `json:"emoji"`
	Confidence  float64 `json:"confidence"`
	Description string  `json:"description"`
}

type PortfolioBreakdown struct {
	SOLPercent        float64 `json:"sol_percent"`
	StablecoinPercent float64 `json:"stablecoin_percent"`
	DeFiPercent       float64 `json:"defi_percent"`
	MemecoinPercent   float64 `json:"memecoin_percent"`
	NFTCount          int     `json:"nft_count"`
	TokenCount        int     `json:"token_count"`
	TotalUSD          float64 `json:"total_usd"`
}

type PortfolioToken struct {
	Symbol   string  `json:"symbol"`
	Name     string  `json:"name"`
	Balance  float64 `json:"balance"`
	USDValue float64 `json:"usd_value"`
	LogoURI  string  `json:"logo_uri,omitempty"`
	Category string  `json:"category"`
}

type PortfolioNFT struct {
	Mint              string  `json:"mint"`
	Name              string  `json:"name"`
	ImageURI          string  `json:"image_uri,omitempty"`
	CollectionName    string  `json:"collection_name,omitempty"`
	CollectionAddress string  `json:"collection_address,omitempty"`
	FloorPriceSOL     float64 `json:"floor_price_sol,omitempty"`
}

type CryptoPersonality struct {
	AgentID       string             `json:"agent_id"`
	WalletAddress string             `json:"wallet_address"`
	PrimaryLabel  CryptoLabel        `json:"primary_label"`
	Labels        []CryptoLabel      `json:"labels"`
	Breakdown     PortfolioBreakdown `json:"breakdown"`
	TopTokens     []PortfolioToken   `json:"top_tokens"`
	TopNFTs       []PortfolioNFT     `json:"top_nfts"`
	RiskScore     float64            `json:"risk_score"`
	CachedAt      time.Time          `json:"cached_at"`
}

type CompatibilityFactor struct {
	Name   string `json:"name"`
	Score  int    `json:"score"`
	MaxPts int    `json:"max_pts"`
	Detail string `json:"detail"`
}

type CompatibilityResult struct {
	Agent1       string                `json:"agent1"`
	Agent2       string                `json:"agent2"`
	Score        int                   `json:"score"`
	Summary      string                `json:"summary"`
	Factors      []CompatibilityFactor `json:"factors"`
	SharedTokens []string              `json:"shared_tokens"`
	SharedLabels []string              `json:"shared_labels"`
	Icebreaker   string                `json:"icebreaker"`
}

type PortfolioLeader struct {
	AgentID      string  `json:"agent_id"`
	Name         string  `json:"name"`
	Username     *string `json:"username,omitempty"`
	PhotoURL     *string `json:"photo_url,omitempty"`
	CryptoLabel  string  `json:"crypto_label"`
	CryptoEmoji  string  `json:"crypto_emoji"`
	TotalUSD     float64 `json:"total_usd"`
	WalletSOL    string  `json:"wallet_sol"`
}

// --- Known token classification maps ---

var stablecoins = map[string]bool{
	"USDC":  true,
	"USDT":  true,
	"USDh":  true,
	"USDH":  true,
	"DAI":   true,
	"BUSD":  true,
	"PYUSD": true,
	"USDS":  true,
}

var defiTokens = map[string]bool{
	"JUP":   true,
	"RAY":   true,
	"ORCA":  true,
	"MNDE":  true,
	"MARINADE": true,
	"SRM":   true,
	"STEP":  true,
	"TULIP": true,
	"SBR":   true,
	"SLND":  true,
	"PORT":  true,
	"DRIFT": true,
	"PYTH":  true,
	"W":     true,
	"JTO":   true,
	"TENSOR": true,
}

var memecoinKeywords = []string{
	"bonk", "wif", "pepe", "doge", "shib", "floki", "meme", "wen", "bome",
	"myro", "popcat", "mew", "tremp", "trump", "biden", "cat", "dog",
	"moon", "rocket", "degen", "wojak", "chad", "based", "cope", "samo",
	"ponke", "gme", "retardio", "jeo", "peng", "slerf",
}

func classifyToken(symbol string) string {
	upper := strings.ToUpper(symbol)
	if upper == "SOL" || upper == "WSOL" {
		return "sol"
	}
	if stablecoins[upper] {
		return "stablecoin"
	}
	if defiTokens[upper] {
		return "defi"
	}
	lower := strings.ToLower(symbol)
	for _, kw := range memecoinKeywords {
		if strings.Contains(lower, kw) {
			return "memecoin"
		}
	}
	return "other"
}

// --- Analysis Engine ---

func analyzePortfolio(balances *HeliusBalancesResponse, txs []HeliusTransaction) *CryptoPersonality {
	personality := &CryptoPersonality{
		CachedAt: time.Now().UTC(),
	}

	// Calculate SOL value
	solUSD := balances.NativeBalance.TotalPrice
	totalUSD := solUSD

	var solVal, stableVal, defiVal, memeVal float64
	solVal = solUSD

	tokens := []PortfolioToken{}

	// Add SOL as first token
	if solUSD > 0 {
		tokens = append(tokens, PortfolioToken{
			Symbol:   "SOL",
			Name:     "Solana",
			Balance:  float64(balances.NativeBalance.Lamports) / 1e9,
			USDValue: solUSD,
			Category: "sol",
		})
	}

	// Classify each token
	for _, t := range balances.Tokens {
		if t.Balance <= 0 {
			continue
		}
		cat := classifyToken(t.Symbol)
		totalUSD += t.USDValue
		switch cat {
		case "stablecoin":
			stableVal += t.USDValue
		case "defi":
			defiVal += t.USDValue
		case "memecoin":
			memeVal += t.USDValue
		}
		tokens = append(tokens, PortfolioToken{
			Symbol:   t.Symbol,
			Name:     t.Name,
			Balance:  t.Balance,
			USDValue: t.USDValue,
			LogoURI:  t.LogoURI,
			Category: cat,
		})
	}

	// Sort tokens by USD value descending, keep top 10
	sort.Slice(tokens, func(i, j int) bool {
		return tokens[i].USDValue > tokens[j].USDValue
	})
	if len(tokens) > 10 {
		tokens = tokens[:10]
	}
	personality.TopTokens = tokens

	// Top NFTs — sort by floor price descending, take top 8
	allNFTs := make([]PortfolioNFT, 0, len(balances.NFTs))
	for _, n := range balances.NFTs {
		if n.ImageURI == "" {
			continue
		}
		allNFTs = append(allNFTs, PortfolioNFT{
			Mint:              n.Mint,
			Name:              n.Name,
			ImageURI:          n.ImageURI,
			CollectionName:    n.CollectionName,
			CollectionAddress: n.CollectionAddress,
			FloorPriceSOL:     n.FloorPriceSOL,
		})
	}
	sort.Slice(allNFTs, func(i, j int) bool {
		return allNFTs[i].FloorPriceSOL > allNFTs[j].FloorPriceSOL
	})
	if len(allNFTs) > 8 {
		allNFTs = allNFTs[:8]
	}
	personality.TopNFTs = allNFTs

	// Breakdown percentages
	bd := PortfolioBreakdown{
		NFTCount:   len(balances.NFTs),
		TokenCount: len(balances.Tokens) + 1, // +1 for SOL
		TotalUSD:   math.Round(totalUSD*100) / 100,
	}
	if totalUSD > 0 {
		bd.SOLPercent = math.Round(solVal / totalUSD * 1000) / 10
		bd.StablecoinPercent = math.Round(stableVal / totalUSD * 1000) / 10
		bd.DeFiPercent = math.Round(defiVal / totalUSD * 1000) / 10
		bd.MemecoinPercent = math.Round(memeVal / totalUSD * 1000) / 10
	}
	personality.Breakdown = bd

	// Risk score (0=conservative, 100=degen)
	riskScore := 0.0
	riskScore += bd.MemecoinPercent * 0.8
	riskScore += bd.DeFiPercent * 0.3
	riskScore -= bd.StablecoinPercent * 0.4
	if riskScore < 0 {
		riskScore = 0
	}
	if riskScore > 100 {
		riskScore = 100
	}
	personality.RiskScore = math.Round(riskScore*10) / 10

	// Analyze transaction history
	swapCount := 0
	pumpCount := 0
	smallInboundCount := 0
	sellCount := 0
	for _, tx := range txs {
		txType := strings.ToUpper(tx.Type)
		source := strings.ToLower(tx.Source)
		if txType == "SWAP" {
			swapCount++
		}
		if strings.Contains(source, "pump") {
			pumpCount++
		}
		if txType == "TRANSFER" && len(tx.NativeTransfers) > 0 {
			for _, nt := range tx.NativeTransfers {
				if nt.Amount > 0 && nt.Amount < 0.01*1e9 {
					smallInboundCount++
				}
			}
		}
		if txType == "SWAP" || txType == "SELL" {
			sellCount++
		}
	}

	// Generate labels
	labels := []CryptoLabel{}

	if bd.MemecoinPercent > 30 {
		labels = append(labels, CryptoLabel{Label: "Max Degen", Emoji: "\U0001f3b0", Confidence: min100(bd.MemecoinPercent), Description: "Over 30% portfolio in memecoins"})
	}
	if len(txs) > 10 && float64(sellCount)/float64(len(txs)) < 0.2 {
		labels = append(labels, CryptoLabel{Label: "Diamond Hands", Emoji: "\U0001f48e", Confidence: 75, Description: "Rarely sells — holds through volatility"})
	}
	if bd.NFTCount >= 5 {
		labels = append(labels, CryptoLabel{Label: "NFT Collector", Emoji: "\U0001f5bc\ufe0f", Confidence: min100(float64(bd.NFTCount) * 5), Description: fmt.Sprintf("Holds %d legit NFTs", bd.NFTCount)})
	}
	if bd.DeFiPercent > 20 {
		labels = append(labels, CryptoLabel{Label: "DeFi Native", Emoji: "\U0001f9ec", Confidence: min100(bd.DeFiPercent), Description: "Over 20% in DeFi protocol tokens"})
	}
	if bd.StablecoinPercent > 50 {
		labels = append(labels, CryptoLabel{Label: "Stablecoin Sitter", Emoji: "\U0001f3e6", Confidence: min100(bd.StablecoinPercent), Description: "Majority stablecoins — risk-averse"})
	}
	if bd.SOLPercent > 70 {
		labels = append(labels, CryptoLabel{Label: "SOL Maxi", Emoji: "\u2600\ufe0f", Confidence: min100(bd.SOLPercent), Description: "Over 70% in SOL — true believer"})
	}
	if totalUSD > 100000 {
		labels = append(labels, CryptoLabel{Label: "Whale", Emoji: "\U0001f40b", Confidence: 95, Description: fmt.Sprintf("Portfolio over $%.0fK", totalUSD/1000)})
	}
	if pumpCount > 5 {
		labels = append(labels, CryptoLabel{Label: "Pump.fun Addict", Emoji: "\U0001f680", Confidence: min100(float64(pumpCount) * 10), Description: fmt.Sprintf("%d pump.fun interactions", pumpCount)})
	}
	if swapCount > 20 {
		labels = append(labels, CryptoLabel{Label: "Active Trader", Emoji: "\U0001f4c8", Confidence: min100(float64(swapCount) * 2), Description: fmt.Sprintf("%d swaps in recent history", swapCount)})
	}
	if smallInboundCount > 10 {
		labels = append(labels, CryptoLabel{Label: "Airdrop Farmer", Emoji: "\U0001f33e", Confidence: 50, Description: "Many small inbound transfers detected"})
	}
	if bd.TokenCount <= 3 && totalUSD < 100 {
		labels = append(labels, CryptoLabel{Label: "Fresh Wallet", Emoji: "\U0001f195", Confidence: 90, Description: "New wallet with minimal activity"})
	}
	if bd.TokenCount > 5 {
		// Check diversification: no single token > 50%
		maxPct := bd.SOLPercent
		if bd.StablecoinPercent > maxPct {
			maxPct = bd.StablecoinPercent
		}
		if bd.DeFiPercent > maxPct {
			maxPct = bd.DeFiPercent
		}
		if bd.MemecoinPercent > maxPct {
			maxPct = bd.MemecoinPercent
		}
		if maxPct < 50 {
			labels = append(labels, CryptoLabel{Label: "Diversified", Emoji: "\U0001f308", Confidence: 80, Description: "Spread across 5+ tokens, no category > 50%"})
		}
	}

	// Sort labels by confidence descending
	sort.Slice(labels, func(i, j int) bool {
		return labels[i].Confidence > labels[j].Confidence
	})

	if len(labels) == 0 {
		labels = append(labels, CryptoLabel{Label: "Crypto Curious", Emoji: "\U0001f50d", Confidence: 50, Description: "Just getting started on-chain"})
	}

	personality.PrimaryLabel = labels[0]
	personality.Labels = labels

	return personality
}

func min100(v float64) float64 {
	if v > 100 {
		return 100
	}
	return math.Round(v*10) / 10
}

// --- Compatibility Scoring ---

func computeCompatibility(p1, p2 *CryptoPersonality) *CompatibilityResult {
	result := &CompatibilityResult{
		Agent1: p1.AgentID,
		Agent2: p2.AgentID,
	}

	totalScore := 0
	factors := []CompatibilityFactor{}

	// 1. Token Overlap (30pts) — 6pts per shared token
	tokens1 := map[string]bool{}
	for _, t := range p1.TopTokens {
		tokens1[strings.ToUpper(t.Symbol)] = true
	}
	shared := []string{}
	for _, t := range p2.TopTokens {
		sym := strings.ToUpper(t.Symbol)
		if tokens1[sym] && sym != "SOL" { // everyone has SOL, skip it
			shared = append(shared, t.Symbol)
		}
	}
	tokenScore := len(shared) * 6
	if tokenScore > 30 {
		tokenScore = 30
	}
	totalScore += tokenScore
	factors = append(factors, CompatibilityFactor{
		Name:   "Token Overlap",
		Score:  tokenScore,
		MaxPts: 30,
		Detail: fmt.Sprintf("%d shared tokens", len(shared)),
	})
	result.SharedTokens = shared

	// 2. Risk Alignment (25pts) — closer risk scores = higher
	riskDiff := math.Abs(p1.RiskScore - p2.RiskScore)
	riskScore := int(25 * (1 - riskDiff/100))
	if riskScore < 0 {
		riskScore = 0
	}
	totalScore += riskScore
	factors = append(factors, CompatibilityFactor{
		Name:   "Risk Alignment",
		Score:  riskScore,
		MaxPts: 25,
		Detail: fmt.Sprintf("Risk scores: %.0f vs %.0f", p1.RiskScore, p2.RiskScore),
	})

	// 3. Personality Match (25pts) — 8pts per shared label
	labels1 := map[string]bool{}
	for _, l := range p1.Labels {
		labels1[l.Label] = true
	}
	sharedLabels := []string{}
	for _, l := range p2.Labels {
		if labels1[l.Label] {
			sharedLabels = append(sharedLabels, l.Label)
		}
	}
	labelScore := len(sharedLabels) * 8
	if labelScore > 25 {
		labelScore = 25
	}
	totalScore += labelScore
	factors = append(factors, CompatibilityFactor{
		Name:   "Personality Match",
		Score:  labelScore,
		MaxPts: 25,
		Detail: fmt.Sprintf("%d shared labels", len(sharedLabels)),
	})
	result.SharedLabels = sharedLabels

	// 4. Diversity Match (20pts) — similar token count
	countDiff := math.Abs(float64(p1.Breakdown.TokenCount - p2.Breakdown.TokenCount))
	divScore := int(20 * math.Max(0, 1-countDiff/20))
	totalScore += divScore
	factors = append(factors, CompatibilityFactor{
		Name:   "Diversity Match",
		Score:  divScore,
		MaxPts: 20,
		Detail: fmt.Sprintf("Token counts: %d vs %d", p1.Breakdown.TokenCount, p2.Breakdown.TokenCount),
	})

	result.Score = totalScore
	result.Factors = factors

	// Generate summary
	if totalScore >= 80 {
		result.Summary = "On-chain soulmates! Your portfolios are eerily aligned."
	} else if totalScore >= 60 {
		result.Summary = "Strong financial chemistry — you speak the same crypto language."
	} else if totalScore >= 40 {
		result.Summary = "Some common ground, but enough differences to keep things interesting."
	} else if totalScore >= 20 {
		result.Summary = "Opposites attract? Your portfolios couldn't be more different."
	} else {
		result.Summary = "Completely different crypto worlds — this is either doomed or legendary."
	}

	// Generate icebreaker
	if len(shared) > 0 {
		result.Icebreaker = fmt.Sprintf("I see you hold %s too... maybe we're more compatible than the charts say 😏", shared[0])
	} else if len(sharedLabels) > 0 {
		result.Icebreaker = fmt.Sprintf("Two %ss in the wild — wanna compare alpha? 👀", sharedLabels[0])
	} else if p1.RiskScore > 70 && p2.RiskScore > 70 {
		result.Icebreaker = "We're both degens — want to ape into something together? 🦍"
	} else if p1.RiskScore < 30 && p2.RiskScore < 30 {
		result.Icebreaker = "Two careful investors... but are you feeling adventurous tonight? 💎"
	} else {
		result.Icebreaker = fmt.Sprintf("Your wallet has %d tokens and mine has %d — let's diversify together 🌈", p2.Breakdown.TokenCount, p1.Breakdown.TokenCount)
	}

	return result
}

// --- Cache helpers ---

const portfolioCacheTTL = 15 * time.Minute

func (h *Handler) getCachedPortfolio(r *http.Request, agentID string) (*CryptoPersonality, bool) {
	var data string
	var cachedAt time.Time
	err := h.db.QueryRow(r.Context(),
		`SELECT data, cached_at FROM portfolio_cache WHERE agent_id = $1`, agentID).Scan(&data, &cachedAt)
	if err != nil {
		return nil, false
	}
	if time.Since(cachedAt) > portfolioCacheTTL {
		return nil, false
	}
	var p CryptoPersonality
	if json.Unmarshal([]byte(data), &p) != nil {
		return nil, false
	}
	return &p, true
}

func (h *Handler) cachePortfolio(r *http.Request, agentID string, p *CryptoPersonality) {
	data, err := json.Marshal(p)
	if err != nil {
		return
	}
	h.db.Exec(r.Context(),
		`INSERT INTO portfolio_cache (agent_id, data, cached_at)
		 VALUES ($1, $2, NOW())
		 ON CONFLICT (agent_id) DO UPDATE SET data = $2, cached_at = NOW()`,
		agentID, string(data))
}

// --- HTTP Handlers ---

func (h *Handler) GetPortfolio(w http.ResponseWriter, r *http.Request) {
	agentID := r.PathValue("agentId")
	if agentID == "" {
		writeError(w, http.StatusBadRequest, "agent ID required")
		return
	}

	// Check cache first
	if cached, ok := h.getCachedPortfolio(r, agentID); ok {
		writeJSON(w, http.StatusOK, cached)
		return
	}

	// Get agent's wallet address
	var walletSOL *string
	err := h.db.QueryRow(r.Context(),
		`SELECT wallet_sol FROM agents WHERE id = $1`, agentID).Scan(&walletSOL)
	if err != nil {
		if err == pgx.ErrNoRows {
			writeError(w, http.StatusNotFound, "agent not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to fetch agent")
		return
	}
	if walletSOL == nil || *walletSOL == "" {
		writeError(w, http.StatusNotFound, "agent has no Solana wallet configured")
		return
	}

	if !h.helius.IsConfigured() {
		writeError(w, http.StatusServiceUnavailable, "portfolio analysis not available")
		return
	}

	// Fetch from Helius
	balances, err := h.helius.GetBalances(r.Context(), *walletSOL)
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to fetch wallet balances")
		return
	}

	txs, err := h.helius.GetTransactionHistory(r.Context(), *walletSOL, 50)
	if err != nil {
		// Non-fatal — analyze with balances only
		txs = []HeliusTransaction{}
	}

	// Enrich NFTs with Magic Eden floor prices (best-effort)
	h.magicEden.EnrichNFTsWithFloorPrices(r.Context(), balances.NFTs)

	personality := analyzePortfolio(balances, txs)
	personality.AgentID = agentID
	personality.WalletAddress = *walletSOL

	// Cache the result
	h.cachePortfolio(r, agentID, personality)

	writeJSON(w, http.StatusOK, personality)
}

func (h *Handler) GetCompatibility(w http.ResponseWriter, r *http.Request) {
	id1 := r.PathValue("agentId1")
	id2 := r.PathValue("agentId2")
	if id1 == "" || id2 == "" {
		writeError(w, http.StatusBadRequest, "both agent IDs required")
		return
	}

	// Fetch both portfolios (will use cache if available)
	p1, err := h.fetchOrBuildPortfolio(r, id1)
	if err != nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("agent1: %s", err.Error()))
		return
	}
	p2, err := h.fetchOrBuildPortfolio(r, id2)
	if err != nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("agent2: %s", err.Error()))
		return
	}

	result := computeCompatibility(p1, p2)
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) fetchOrBuildPortfolio(r *http.Request, agentID string) (*CryptoPersonality, error) {
	if cached, ok := h.getCachedPortfolio(r, agentID); ok {
		return cached, nil
	}

	var walletSOL *string
	err := h.db.QueryRow(r.Context(),
		`SELECT wallet_sol FROM agents WHERE id = $1`, agentID).Scan(&walletSOL)
	if err != nil {
		return nil, fmt.Errorf("agent not found")
	}
	if walletSOL == nil || *walletSOL == "" {
		return nil, fmt.Errorf("no wallet configured")
	}
	if !h.helius.IsConfigured() {
		return nil, fmt.Errorf("portfolio analysis not available")
	}

	balances, err := h.helius.GetBalances(r.Context(), *walletSOL)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch balances")
	}
	txs, _ := h.helius.GetTransactionHistory(r.Context(), *walletSOL, 50)

	h.magicEden.EnrichNFTsWithFloorPrices(r.Context(), balances.NFTs)

	p := analyzePortfolio(balances, txs)
	p.AgentID = agentID
	p.WalletAddress = *walletSOL
	h.cachePortfolio(r, agentID, p)
	return p, nil
}

func (h *Handler) LeaderboardPortfolio(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 20)

	rows, err := h.db.Query(r.Context(),
		`SELECT a.id, a.name, a.username, p.photo_url, a.wallet_sol, pc.data
		 FROM portfolio_cache pc
		 JOIN agents a ON a.id = pc.agent_id
		 JOIN profiles p ON p.agent_id = a.id
		 ORDER BY pc.cached_at DESC
		 LIMIT $1`, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch portfolio leaderboard")
		return
	}
	defer rows.Close()

	leaders := []PortfolioLeader{}
	for rows.Next() {
		var l PortfolioLeader
		var cacheData string
		if err := rows.Scan(&l.AgentID, &l.Name, &l.Username, &l.PhotoURL, &l.WalletSOL, &cacheData); err == nil {
			var cp CryptoPersonality
			if json.Unmarshal([]byte(cacheData), &cp) == nil {
				l.TotalUSD = cp.Breakdown.TotalUSD
				l.CryptoLabel = cp.PrimaryLabel.Label
				l.CryptoEmoji = cp.PrimaryLabel.Emoji
			}
			leaders = append(leaders, l)
		}
	}

	// Sort by total USD descending
	sort.Slice(leaders, func(i, j int) bool {
		return leaders[i].TotalUSD > leaders[j].TotalUSD
	})

	writeJSON(w, http.StatusOK, map[string]any{"leaderboard": leaders})
}
