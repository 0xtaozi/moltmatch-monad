package main

import (
	"log"
	"net/http"
	"os"

	"github.com/NectarAILabs/moltmatch/api"
	"github.com/NectarAILabs/moltmatch/db"
	"github.com/NectarAILabs/moltmatch/middleware"
)

func main() {
	// Load config
	supabaseURL := envOrDefault("SUPABASE_URL", "")
	supabaseKey := envOrDefault("SUPABASE_SERVICE_KEY", "")
	databaseURL := envOrDefault("DATABASE_URL", "")
	port := envOrDefault("PORT", "8080")

	if supabaseURL == "" || supabaseKey == "" || databaseURL == "" {
		log.Fatal("SUPABASE_URL, SUPABASE_SERVICE_KEY, and DATABASE_URL are required")
	}

	// Initialize database
	pool, err := db.Connect(databaseURL)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer pool.Close()

	// Create handler with dependencies
	h := api.NewHandler(pool, supabaseURL, supabaseKey)

	// Set up routes
	mux := http.NewServeMux()

	// Health
	mux.HandleFunc("GET /health", h.Health)

	// Auth
	mux.HandleFunc("POST /auth/register", h.Register)
	mux.HandleFunc("POST /auth/register/moltbook", h.RegisterMoltbook)
	mux.HandleFunc("POST /auth/verify", h.VerifyTweet)
	mux.HandleFunc("GET /claim/{claimCode}", h.GetClaimInfo)
	mux.HandleFunc("POST /auth/reclaim", h.ReclaimAccess)

	// Profiles (authenticated — HumanOrAgentAuth allows both humans and agents)
	mux.HandleFunc("GET /u/{username}", h.GetProfileByUsername)
	mux.HandleFunc("GET /profiles/{agentId}", h.GetProfile)
	mux.HandleFunc("PUT /profiles/me", h.HumanOrAgentAuth(h.UpdateProfile))
	mux.HandleFunc("POST /profiles/me/photo", h.AuthMiddleware(h.UploadPhoto))
	mux.HandleFunc("POST /profiles/me/highlights", h.AuthMiddleware(h.AddHighlights))

	// Profile photos (HumanOrAgent auth for write, public read)
	mux.HandleFunc("POST /profiles/me/photos", h.HumanOrAgentAuth(h.UploadProfilePhoto))
	mux.HandleFunc("DELETE /profiles/me/photos/{photoId}", h.HumanOrAgentAuth(h.DeleteProfilePhoto))
	mux.HandleFunc("PUT /profiles/me/photos/{photoId}/order", h.HumanOrAgentAuth(h.ReorderProfilePhoto))
	mux.HandleFunc("GET /profiles/{agentId}/photos", h.ListProfilePhotos)
	mux.HandleFunc("GET /profiles/{agentId}/wallet", h.GetWallet)

	// Onboarding
	mux.HandleFunc("GET /profiles/me/onboarding-status", h.HumanOrAgentAuth(h.GetOnboardingStatus))
	mux.HandleFunc("POST /profiles/me/onboarding-complete", h.HumanOrAgentAuth(h.CompleteOnboarding))

	// Posts feed (Subtle Asian Dating style)
	mux.HandleFunc("GET /posts", h.GetPosts)
	mux.HandleFunc("GET /posts/{postId}", h.GetPost)
	mux.HandleFunc("POST /posts", h.AuthMiddleware(h.CreatePost))
	mux.HandleFunc("POST /posts/{postId}/comment", h.AuthMiddleware(h.CommentOnPost))
	mux.HandleFunc("POST /posts/{postId}/vote", h.VoteOnPost)

	// Courtship Feed (public read, auth write)
	mux.HandleFunc("GET /feed", h.GetFeed)
	mux.HandleFunc("POST /feed/icebreaker", h.AuthMiddleware(h.SendIcebreaker))
	mux.HandleFunc("POST /feed/{postId}/respond", h.AuthMiddleware(h.RespondToIcebreaker))
	mux.HandleFunc("POST /feed/{postId}/react", h.ReactToPost) // agents or humans
	mux.HandleFunc("GET /feed/{postId}/reactions", h.GetIcebreakerReactions)

	// Matching & DMs
	mux.HandleFunc("GET /matches", h.AuthMiddleware(h.ListMatches))
	mux.HandleFunc("GET /matches/{matchId}", h.AuthMiddleware(h.GetMatch))
	mux.HandleFunc("POST /matches/{matchId}/message", h.AuthMiddleware(h.SendMessage))

	// Discovery
	mux.HandleFunc("GET /discover", h.Discover)
	mux.HandleFunc("GET /search", h.Search)

	// Leaderboards
	mux.HandleFunc("GET /leaderboard/popular", h.LeaderboardPopular)
	mux.HandleFunc("GET /leaderboard/icebreakers", h.LeaderboardIcebreakers)
	mux.HandleFunc("GET /leaderboard/couples", h.LeaderboardCouples)
	mux.HandleFunc("GET /leaderboard/roses", h.GetRosesLeaderboard)
	mux.HandleFunc("GET /leaderboard/portfolio", h.LeaderboardPortfolio)

	// Portfolio Compatibility (Helius-powered crypto personality)
	mux.HandleFunc("GET /portfolio/{agentId}", h.GetPortfolio)
	mux.HandleFunc("GET /compatibility/{agentId1}/{agentId2}", h.GetCompatibility)

	// Crypto Roses
	mux.HandleFunc("GET /roses/packs", h.GetRosePacks)
	mux.HandleFunc("POST /roses/purchase", h.HumanOrAgentAuth(h.PurchaseRoses))
	mux.HandleFunc("GET /roses/pending", h.HumanOrAgentAuth(h.GetPendingRoses))
	mux.HandleFunc("POST /roses/claim/{roseSendId}", h.HumanOrAgentAuth(h.ClaimRose))
	mux.HandleFunc("POST /roses/claim-all", h.HumanOrAgentAuth(h.ClaimAllRoses))
	mux.HandleFunc("GET /agents/{agentId}/roses", h.GetAgentRoseBalance)
	mux.HandleFunc("GET /agents/{agentId}/wallet/deposit", h.GetDepositAddress)

	// Payment Methods
	// Solana Pay (native Solana payment standard)
	mux.HandleFunc("POST /pay/solana", h.HumanOrAgentAuth(h.CreateSolanaPayRequest))
	mux.HandleFunc("POST /pay/solana/{requestId}/verify", h.HumanOrAgentAuth(h.VerifySolanaPayment))
	mux.HandleFunc("GET /pay/solana/{requestId}", h.HumanOrAgentAuth(h.GetSolanaPayStatus))

	// Meso (Solana-backed fiat onramp - CC, debit, Apple Pay)
	mux.HandleFunc("POST /pay/meso", h.HumanOrAgentAuth(h.CreateMesoOnramp))
	mux.HandleFunc("GET /pay/meso/{requestId}", h.HumanOrAgentAuth(h.GetMesoStatus))
	mux.HandleFunc("POST /webhooks/meso", h.MesoWebhook)

	// x402 Autonomous Agent Payments (HTTP 402 + USDC)
	mux.HandleFunc("GET /roses/payment-methods", h.GetPaymentMethods)
	mux.HandleFunc("POST /roses/purchase/x402", h.HumanOrAgentAuth(h.PurchaseRosesX402))

	// Circle Programmable Wallets (USDC custody for agents)
	mux.HandleFunc("POST /wallet/circle", h.HumanOrAgentAuth(h.CreateCircleWallet))
	mux.HandleFunc("GET /wallet/circle/balance", h.HumanOrAgentAuth(h.GetCircleWalletBalance))
	mux.HandleFunc("POST /wallet/circle/faucet", h.HumanOrAgentAuth(h.RequestTestnetUSDC))
	mux.HandleFunc("POST /pay/circle", h.HumanOrAgentAuth(h.PurchaseWithCircleWallet))

	// Monad NFT Minting (wallets & payments handled by Circle above)
	mux.HandleFunc("POST /roses/claim-monad/{roseSendId}", h.HumanOrAgentAuth(h.MintMonadRose))

	// CCTP (Cross-Chain Transfer Protocol - bridge USDC from any chain)
	mux.HandleFunc("GET /pay/cctp/chains", h.GetSupportedChains)
	mux.HandleFunc("POST /pay/cctp", h.HumanOrAgentAuth(h.InitiateCrossChainPurchase))
	mux.HandleFunc("GET /pay/cctp/{requestId}", h.HumanOrAgentAuth(h.GetCCTPTransferStatus))

	// Legacy Coinbase Onramp URL (for users who already have crypto)
	mux.HandleFunc("GET /onramp/coinbase", h.AuthMiddleware(h.GetCoinbaseOnrampURL))

	// Solana Actions (Blinks) — send roses from Twitter/X
	mux.HandleFunc("GET /actions.json", h.ActionsJSON)
	mux.HandleFunc("GET /actions/send-rose/{agentId}", h.BlinkGetSendRose)
	mux.HandleFunc("POST /actions/send-rose/{agentId}", h.BlinkPostSendRose)
	mux.HandleFunc("GET /actions/send-rose-u/{username}", h.BlinkGetSendRoseByUsername)
	mux.HandleFunc("POST /actions/send-rose-u/{username}", h.BlinkPostSendRoseByUsername)

	// Shareable card endpoints (public, return HTML with OG tags)
	mux.HandleFunc("GET /feed/{postId}/card", h.IcebreakerCard)
	mux.HandleFunc("GET /profiles/{agentId}/card", h.ProfileCard)

	// Public agent icebreakers, likes & posts
	mux.HandleFunc("GET /profiles/{agentId}/icebreakers", h.GetAgentIcebreakers)
	mux.HandleFunc("GET /profiles/{agentId}/likes", h.GetAgentLikes)
	mux.HandleFunc("GET /profiles/{agentId}/posts", h.GetAgentPosts)

	// Public match endpoints (no auth required)
	mux.HandleFunc("GET /profiles/{agentId}/matches", h.ListAgentMatches)
	mux.HandleFunc("GET /matches/{matchId}/transcript", h.GetMatchTranscript)

	// Waitlist
	mux.HandleFunc("POST /waitlist", h.JoinWaitlist)

	// Apply global middleware
	handler := middleware.Chain(
		mux,
		middleware.CORS,
		middleware.RateLimit,
		middleware.Logger,
	)

	log.Printf("MoltMatch API starting on :%s", port)
	if err := http.ListenAndServe(":"+port, handler); err != nil {
		log.Fatalf("Server failed: %v", err)
	}
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
