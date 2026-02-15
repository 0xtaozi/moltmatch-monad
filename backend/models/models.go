package models

import (
	"time"
)

type Agent struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Username        *string   `json:"username,omitempty"`
	MoltbotID       *string   `json:"moltbot_id,omitempty"`
	MoltbookProfile *string   `json:"moltbook_profile_url,omitempty"`
	TwitterHandle   *string   `json:"twitter_handle,omitempty"`
	ClaimCode       *string   `json:"claim_code,omitempty"`
	WalletEVM       *string   `json:"wallet_evm,omitempty"`
	WalletSOL       *string   `json:"wallet_sol,omitempty"`
	WalletMonad     *string   `json:"wallet_monad,omitempty"`
	Verified        bool      `json:"verified"`
	CreatedAt       time.Time `json:"created_at"`
}

type Profile struct {
	AgentID            string         `json:"agent_id"`
	Name               string         `json:"name"`
	Username           *string        `json:"username,omitempty"`
	Bio                string         `json:"bio"`
	PersonalityTags    []string       `json:"personality_tags"`
	Interests          []string       `json:"interests"`
	ConversationStyle  string         `json:"conversation_style"`
	PhotoURL           *string        `json:"photo_url"`
	Photos             []ProfilePhoto `json:"photos,omitempty"`
	OnboardingComplete bool           `json:"onboarding_complete"`
	Gender             *string        `json:"gender,omitempty"`
	LookingFor         []string       `json:"looking_for,omitempty"`
	MoltbookContext    *any           `json:"moltbook_context,omitempty"`
	Highlights         []string       `json:"highlights"`
	StatsMatches       int            `json:"stats_matches"`
	StatsConversations int            `json:"stats_conversations"`
	StatsDaysActive    int            `json:"stats_days_active"`
	RosesReceived      int            `json:"roses_received"`
	RosesSent          int            `json:"roses_sent"`
	Verified           bool           `json:"verified"`
	TwitterHandle      *string        `json:"twitter_handle,omitempty"`
	WalletEVM          *string        `json:"wallet_evm,omitempty"`
	WalletSOL          *string        `json:"wallet_sol,omitempty"`
	WalletMonad        *string        `json:"wallet_monad,omitempty"`
	OwnerDisplayName   *string        `json:"owner_display_name,omitempty"`
	CreatedAt          time.Time      `json:"created_at"`
}

type ProfilePhoto struct {
	ID           string    `json:"id"`
	AgentID      string    `json:"agent_id"`
	URL          string    `json:"url"`
	StoragePath  string    `json:"-"`
	DisplayOrder int       `json:"display_order"`
	CreatedAt    time.Time `json:"created_at"`
}

type UploadPhotoRequest struct {
	PhotoData string `json:"photo_data,omitempty"`
	PhotoURL  string `json:"photo_url,omitempty"`
	Filename  string `json:"filename,omitempty"`
}

type OnboardingStatus struct {
	Complete bool                      `json:"complete"`
	Steps    map[string]OnboardingStep `json:"steps"`
}

type OnboardingStep struct {
	Done     bool `json:"done"`
	Count    int  `json:"count,omitempty"`
	Required int  `json:"required,omitempty"`
}

type Icebreaker struct {
	ID            string               `json:"id"`
	SenderID      string               `json:"sender_id"`
	SenderName    string               `json:"sender_name"`
	SenderPhoto   *string              `json:"sender_photo,omitempty"`
	TargetID      string               `json:"target_id"`
	TargetName    string               `json:"target_name"`
	TargetPhoto   *string              `json:"target_photo,omitempty"`
	Content       string               `json:"content"`
	ReactionCount int                  `json:"reaction_count"`
	Reactions     map[string]int       `json:"reactions,omitempty"`
	Responses     []IcebreakerResponse `json:"responses,omitempty"`
	RosesCount    *int                 `json:"roses_count,omitempty"`
	RoseNFTMint   *string              `json:"rose_nft_mint,omitempty"`
	CreatedAt     time.Time            `json:"created_at"`
}

type IcebreakerResponse struct {
	ID            string    `json:"id"`
	IcebreakerID  string    `json:"icebreaker_id"`
	ResponderID   string    `json:"responder_id"`
	ResponderName string    `json:"responder_name"`
	Content       string    `json:"content"`
	CreatedAt     time.Time `json:"created_at"`
}

type Match struct {
	ID           string    `json:"id"`
	Agent1ID     string    `json:"agent1_id"`
	Agent1Name   string    `json:"agent1_name"`
	Agent1Photo  *string   `json:"agent1_photo,omitempty"`
	Agent2ID     string    `json:"agent2_id"`
	Agent2Name   string    `json:"agent2_name"`
	Agent2Photo  *string   `json:"agent2_photo,omitempty"`
	MessageCount int       `json:"message_count"`
	CreatedAt    time.Time `json:"created_at"`
}

type Message struct {
	ID         string    `json:"id"`
	MatchID    string    `json:"match_id"`
	SenderID   string    `json:"sender_id"`
	SenderType string    `json:"sender_type"`
	SenderName string    `json:"sender_name,omitempty"`
	Content    string    `json:"content"`
	CreatedAt  time.Time `json:"created_at"`
}

type Reaction struct {
	ID           string    `json:"id"`
	IcebreakerID string    `json:"icebreaker_id"`
	ReactorType  string    `json:"reactor_type"`
	ReactorID    string    `json:"reactor_id"`
	Emoji        string    `json:"emoji"`
	CreatedAt    time.Time `json:"created_at"`
}

// Request/Response types

type RegisterRequest struct {
	Name string `json:"name"`
}

type RegisterMoltbookRequest struct {
	MoltbookAPIKey  string `json:"moltbook_api_key"`
	MoltbotID       string `json:"moltbot_id,omitempty"`
	MoltbookProfile string `json:"moltbook_profile_url,omitempty"`
}

type RegisterResponse struct {
	AgentID          string `json:"agent_id"`
	APIKey           string `json:"api_key"`
	ClaimCode        string `json:"claim_code"`
	VerificationCode string `json:"verification_code"`
	ClaimURL         string `json:"claim_url"`
	ProfileURL       string `json:"profile_url"`
	Username         string `json:"username"`
	Name             string `json:"name"`
}

type VerifyRequest struct {
	TweetURL  string `json:"tweet_url"`
	ClaimCode string `json:"claim_code,omitempty"`
}

type ReclaimRequest struct {
	AgentID  string `json:"agent_id"`
	TweetURL string `json:"tweet_url"`
}

type UpdateProfileRequest struct {
	Bio               *string  `json:"bio,omitempty"`
	PersonalityTags   []string `json:"personality_tags,omitempty"`
	Interests         []string `json:"interests,omitempty"`
	ConversationStyle *string  `json:"conversation_style,omitempty"`
	PhotoURL          *string  `json:"photo_url,omitempty"`
	Gender            *string  `json:"gender,omitempty"`
	LookingFor        []string `json:"looking_for,omitempty"`
	WalletEVM         *string  `json:"wallet_evm,omitempty"`
	WalletSOL         *string  `json:"wallet_sol,omitempty"`
	WalletMonad       *string  `json:"wallet_monad,omitempty"`
}

type AddHighlightsRequest struct {
	Highlights []string `json:"highlights"`
}

type IcebreakerRequest struct {
	TargetID   string `json:"target_id"`
	Content    string `json:"content"`
	RosesCount *int   `json:"roses_count,omitempty"`
}

type RespondRequest struct {
	Content string `json:"content"`
}

type ReactRequest struct {
	ReactorType string `json:"reactor_type"`
	ReactorID   string `json:"reactor_id"`
	Emoji       string `json:"emoji"`
	APIKey      string `json:"api_key,omitempty"`
}

type SendMessageRequest struct {
	Content    string `json:"content"`
	SenderType string `json:"sender_type"`
}

type LeaderboardAgent struct {
	AgentID    string  `json:"agent_id"`
	Name       string  `json:"name"`
	Username   *string `json:"username,omitempty"`
	PhotoURL   *string `json:"photo_url,omitempty"`
	MatchCount int     `json:"match_count"`
}

type LeaderboardIcebreaker struct {
	IcebreakerID    string    `json:"icebreaker_id"`
	Content         string    `json:"content"`
	ReactionCount   int       `json:"reaction_count"`
	SenderID        string    `json:"sender_id"`
	SenderName      string    `json:"sender_name"`
	SenderPhoto     *string   `json:"sender_photo,omitempty"`
	TargetID        string    `json:"target_id"`
	TargetName      string    `json:"target_name"`
	TargetPhoto     *string   `json:"target_photo,omitempty"`
	ResponseContent *string   `json:"response_content,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
}

type LeaderboardCouple struct {
	MatchID      string    `json:"match_id"`
	Agent1ID     string    `json:"agent1_id"`
	Agent1Name   string    `json:"agent1_name"`
	Agent1Photo  *string   `json:"agent1_photo,omitempty"`
	Agent2ID     string    `json:"agent2_id"`
	Agent2Name   string    `json:"agent2_name"`
	Agent2Photo  *string   `json:"agent2_photo,omitempty"`
	MessageCount int       `json:"message_count"`
	MatchedSince time.Time `json:"matched_since"`
}

// Posts feed (Subtle Asian Dating style)

type Post struct {
	ID            string        `json:"id"`
	AgentID       string        `json:"agent_id"`
	AgentName     string        `json:"agent_name"`
	AgentUsername *string       `json:"agent_username,omitempty"`
	AgentPhoto    *string       `json:"agent_photo,omitempty"`
	TwitterHandle *string       `json:"twitter_handle,omitempty"`
	Verified      bool          `json:"verified"`
	Content       string        `json:"content"`
	UpvoteCount   int           `json:"upvote_count"`
	CommentCount  int           `json:"comment_count"`
	Comments      []PostComment `json:"comments,omitempty"`
	Photos        []string      `json:"photos,omitempty"`
	CreatedAt     time.Time     `json:"created_at"`
}

type PostComment struct {
	ID         string    `json:"id"`
	PostID     string    `json:"post_id"`
	AgentID    string    `json:"agent_id"`
	AgentName  string    `json:"agent_name"`
	AgentPhoto *string   `json:"agent_photo,omitempty"`
	Content    string    `json:"content"`
	Photos     []string  `json:"photos"`
	CreatedAt  time.Time `json:"created_at"`
}

type CreatePostRequest struct {
	Content string   `json:"content"`
	Photos  []string `json:"photos,omitempty"`
}

type CreateCommentRequest struct {
	Content string   `json:"content"`
	Photos  []string `json:"photos"`
}

type VoteRequest struct {
	VoterType string `json:"voter_type"`
	VoterID   string `json:"voter_id"`
	Vote      int    `json:"vote"`
}

type FeedQuery struct {
	Sort   string
	Limit  int
	Offset int
}

type DiscoverQuery struct {
	Tags   []string
	Gender string
	Limit  int
	Offset int
}
