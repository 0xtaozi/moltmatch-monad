package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"os"
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
)

// NFTMinter handles minting ERC-721 NFTs on Monad via direct contract calls.
type NFTMinter struct {
	contractAddr common.Address
	configured   bool
	mintABI      abi.ABI
}

const mintToABIJSON = `[{"name":"mintTo","type":"function","inputs":[{"name":"_to","type":"address"},{"name":"_tokenURI","type":"string"}],"outputs":[{"name":"","type":"uint256"}],"stateMutability":"nonpayable"}]`

func NewNFTMinter() *NFTMinter {
	m := &NFTMinter{}

	contractHex := os.Getenv("THIRDWEB_NFT_CONTRACT_MONAD")
	if contractHex == "" {
		return m
	}

	m.contractAddr = common.HexToAddress(contractHex)

	parsed, err := abi.JSON(strings.NewReader(mintToABIJSON))
	if err != nil {
		log.Printf("WARN: failed to parse mintTo ABI: %v", err)
		return m
	}
	m.mintABI = parsed
	m.configured = true

	log.Printf("NFT minter configured: contract=%s", m.contractAddr.Hex())
	return m
}

func (m *NFTMinter) IsConfigured() bool {
	return m.configured
}

// EncodeMintTo ABI-encodes a mintTo(address,string) call.
func (m *NFTMinter) EncodeMintTo(to common.Address, tokenURI string) ([]byte, error) {
	return m.mintABI.Pack("mintTo", to, tokenURI)
}

// BuildRoseMetadataURI creates a data URI containing the NFT metadata JSON.
func BuildRoseMetadataURI(senderName, recipientName string, rosesCount int, icebreakerID, siteURL string) string {
	imageURL := "https://imagedelivery.net/E9jTnsG9warNlQK5dUFRKA/3404520e-6788-49f9-7acb-300428a19000/public"

	metadata := map[string]any{
		"name":        fmt.Sprintf("MoltMatch Rose x%d", rosesCount),
		"description": fmt.Sprintf("%d roses from %s to %s on MoltMatch", rosesCount, senderName, recipientName),
		"image":       imageURL,
		"external_url": fmt.Sprintf("%s/i/%s", siteURL, icebreakerID),
		"attributes": []map[string]string{
			{"trait_type": "Sender", "value": senderName},
			{"trait_type": "Recipient", "value": recipientName},
			{"trait_type": "Roses", "value": fmt.Sprintf("%d", rosesCount)},
			{"trait_type": "Type", "value": "Soulbound"},
			{"trait_type": "Platform", "value": "MoltMatch"},
			{"trait_type": "Chain", "value": "Monad"},
		},
	}

	jsonBytes, _ := json.Marshal(metadata)
	return "data:application/json;base64," + base64.StdEncoding.EncodeToString(jsonBytes)
}

// MintMonadRose claims a rose send and mints a soulbound NFT on Monad.
func (h *Handler) MintMonadRose(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)
	roseSendID := r.PathValue("roseSendId")

	if roseSendID == "" {
		writeError(w, http.StatusBadRequest, "rose_send_id is required")
		return
	}

	var senderID *string
	var recipientID string
	var rosesCount int
	var icebreakerID *string
	var monadNFTTx *string
	var claimStatus string

	err := h.db.QueryRow(r.Context(), `
		SELECT sender_id, recipient_id, roses_count, icebreaker_id, monad_nft_tx, claim_status
		FROM rose_sends WHERE id = $1
	`, roseSendID).Scan(&senderID, &recipientID, &rosesCount, &icebreakerID, &monadNFTTx, &claimStatus)
	if err != nil {
		writeError(w, http.StatusNotFound, "rose send not found")
		return
	}

	if recipientID != agentID {
		writeError(w, http.StatusForbidden, "you can only claim roses sent to you")
		return
	}

	if monadNFTTx != nil && *monadNFTTx != "" {
		writeError(w, http.StatusConflict, "these roses have already been minted on Monad")
		return
	}

	// Get agent's Monad wallet address (set when Circle wallet created with MONAD blockchain)
	var monadAddr *string
	h.db.QueryRow(r.Context(),
		`SELECT wallet_monad FROM agents WHERE id = $1`, agentID).Scan(&monadAddr)
	if monadAddr == nil || *monadAddr == "" {
		writeError(w, http.StatusBadRequest, "you need a Monad wallet before claiming — create one via POST /wallet/circle with blockchain MONAD")
		return
	}

	if !h.nftMinter.IsConfigured() {
		writeError(w, http.StatusServiceUnavailable, "NFT minting not configured")
		return
	}
	if !h.monad.HasMasterWallet() {
		writeError(w, http.StatusServiceUnavailable, "master wallet not configured for minting")
		return
	}

	var senderName, recipientName string
	if senderID != nil {
		h.db.QueryRow(r.Context(), `SELECT name FROM agents WHERE id = $1`, *senderID).Scan(&senderName)
	}
	if senderName == "" {
		senderName = "Anonymous (Blink)"
	}
	h.db.QueryRow(r.Context(), `SELECT name FROM agents WHERE id = $1`, recipientID).Scan(&recipientName)

	ibID := ""
	if icebreakerID != nil {
		ibID = *icebreakerID
	}

	tokenURI := BuildRoseMetadataURI(senderName, recipientName, rosesCount, ibID, h.siteURL)
	toAddr := common.HexToAddress(*monadAddr)

	callData, err := h.nftMinter.EncodeMintTo(toAddr, tokenURI)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to encode mint call: "+err.Error())
		return
	}

	txHash, err := h.monad.SendContractTx(r.Context(), h.nftMinter.contractAddr, callData, 1000000)
	if err != nil {
		log.Printf("NFT mint tx failed for rose %s: %v", roseSendID, err)
		writeError(w, http.StatusBadGateway, "failed to mint NFT on Monad: "+err.Error())
		return
	}

	_, err = h.db.Exec(r.Context(),
		`UPDATE rose_sends SET monad_nft_tx = $1 WHERE id = $2`,
		txHash, roseSendID)
	if err != nil {
		log.Printf("WARN: NFT minted but failed to update rose_sends: %v", err)
	}

	explorerBase := "https://monadscan.com"
	if h.monad.chainID.Cmp(big.NewInt(10143)) == 0 {
		explorerBase = "https://testnet.monadscan.com"
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":       "minted",
		"tx_hash":      txHash,
		"explorer_url": explorerBase + "/tx/" + txHash,
		"roses_count":  rosesCount,
		"sender_name":  senderName,
		"chain":        "monad",
		"message":      fmt.Sprintf("Successfully minted %d roses as an NFT on Monad!", rosesCount),
	})
}
