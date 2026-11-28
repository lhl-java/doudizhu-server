package platform

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Bridge decouples the standalone multiplayer Doudizhu server (server-ddz)
// from upstream xuanming-server-mmo (server-base). server-ddz NEVER imports
// or depends on upstream battle/scene code — it only talks over this minimal
// ledger & HMAC ticket boundary.
type Bridge interface {
	LoadBeans(ctx context.Context, playerID uint64) (int64, error)
	CommitSettlement(ctx context.Context, req SettlementCommit) (int64, error)
	IssueTicket(playerID uint64, tableID uint64, ttl time.Duration) string
	VerifyTicket(ticket string, playerID uint64, tableID uint64) error
}

type SettlementCommit struct {
	IdempotencyKey string `json:"idempotency_key"`
	TableID        uint64 `json:"table_id"`
	RoundNo        uint32 `json:"round_no"`
	PlayerID       uint64 `json:"player_id"`
	DeltaBeans     int64  `json:"delta_beans"`
	FinalBeans     int64  `json:"final_beans"`
	Reason         string `json:"reason"`
}

// MemoryBridge is the zero-dependency default for standalone local multiplayer
// testing and automated tests.
type MemoryBridge struct {
	mu           sync.Mutex
	defaultBeans int64
	secret       string
	balances     map[uint64]int64
	committed    map[string]int64
}

func NewMemoryBridge(defaultStartBeans int64, ticketSecret string) *MemoryBridge {
	return &MemoryBridge{
		defaultBeans: defaultStartBeans,
		secret:       ticketSecret,
		balances:     make(map[uint64]int64),
		committed:    make(map[string]int64),
	}
}

func (b *MemoryBridge) LoadBeans(_ context.Context, playerID uint64) (int64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if v, ok := b.balances[playerID]; ok {
		return v, nil
	}
	b.balances[playerID] = b.defaultBeans
	return b.defaultBeans, nil
}

func (b *MemoryBridge) CommitSettlement(_ context.Context, req SettlementCommit) (int64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if prev, dup := b.committed[req.IdempotencyKey]; dup {
		return prev, nil
	}
	cur, ok := b.balances[req.PlayerID]
	if !ok {
		cur = b.defaultBeans
	}
	next := cur + req.DeltaBeans
	if next < 0 {
		next = 0
	}
	b.balances[req.PlayerID] = next
	b.committed[req.IdempotencyKey] = next
	return next, nil
}

func (b *MemoryBridge) IssueTicket(playerID uint64, tableID uint64, ttl time.Duration) string {
	return signHMACTicket(b.secret, playerID, tableID, time.Now().Add(ttl).Unix())
}

func (b *MemoryBridge) VerifyTicket(ticket string, playerID uint64, tableID uint64) error {
	return verifyHMACTicket(b.secret, ticket, playerID, tableID, time.Now().Unix())
}

// XuanmingHTTPBridge connects the standalone Doudizhu server to an external
// xuanming-server-base gateway/ledger HTTP service over the network, keeping
// the two repositories 100% independent at source and build time.
type XuanmingHTTPBridge struct {
	baseURL string
	apiKey  string
	secret  string
	client  *http.Client
}

func NewXuanmingHTTPBridge(baseURL, apiKey, ticketSecret string) *XuanmingHTTPBridge {
	return &XuanmingHTTPBridge{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		secret:  ticketSecret,
		client:  &http.Client{Timeout: 5 * time.Second},
	}
}

func (b *XuanmingHTTPBridge) LoadBeans(ctx context.Context, playerID uint64) (int64, error) {
	url := fmt.Sprintf("%s/internal/doudizhu/balance?player_id=%d", b.baseURL, playerID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	if b.apiKey != "" {
		req.Header.Set("X-Internal-Key", b.apiKey)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("platform balance HTTP %d", resp.StatusCode)
	}
	var out struct {
		Beans int64 `json:"beans"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, err
	}
	return out.Beans, nil
}

func (b *XuanmingHTTPBridge) CommitSettlement(ctx context.Context, commit SettlementCommit) (int64, error) {
	raw, _ := json.Marshal(commit)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.baseURL+"/internal/doudizhu/settle", bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if b.apiKey != "" {
		req.Header.Set("X-Internal-Key", b.apiKey)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("platform settle HTTP %d", resp.StatusCode)
	}
	var out struct {
		FinalBeans int64 `json:"final_beans"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, err
	}
	return out.FinalBeans, nil
}

func (b *XuanmingHTTPBridge) IssueTicket(playerID uint64, tableID uint64, ttl time.Duration) string {
	return signHMACTicket(b.secret, playerID, tableID, time.Now().Add(ttl).Unix())
}

func (b *XuanmingHTTPBridge) VerifyTicket(ticket string, playerID uint64, tableID uint64) error {
	return verifyHMACTicket(b.secret, ticket, playerID, tableID, time.Now().Unix())
}

// Ticket format: "<playerID>:<tableID>:<expUnix>:<hmacHex>"
func signHMACTicket(secret string, playerID uint64, tableID uint64, expUnix int64) string {
	payload := fmt.Sprintf("%d:%d:%d", playerID, tableID, expUnix)
	if secret == "" {
		return payload + ":dev"
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(payload))
	return payload + ":" + hex.EncodeToString(mac.Sum(nil))
}

func verifyHMACTicket(secret, ticket string, playerID uint64, tableID uint64, nowUnix int64) error {
	// Dev mode: empty secret allows ticketless or ":dev" tickets for rapid local testing.
	if secret == "" {
		return nil
	}
	parts := strings.Split(strings.TrimSpace(ticket), ":")
	if len(parts) != 4 {
		return errors.New("invalid ticket format")
	}
	pid, err := strconv.ParseUint(parts[0], 10, 64)
	if err != nil || pid != playerID {
		return errors.New("ticket player mismatch")
	}
	tid, err := strconv.ParseUint(parts[1], 10, 64)
	if err != nil || (tableID != 0 && tid != tableID) {
		return errors.New("ticket table mismatch")
	}
	exp, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || nowUnix > exp {
		return errors.New("ticket expired")
	}
	payload := fmt.Sprintf("%d:%d:%d", pid, tid, exp)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(payload))
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(parts[3])) {
		return errors.New("ticket signature mismatch")
	}
	return nil
}
