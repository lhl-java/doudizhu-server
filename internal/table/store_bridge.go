package table

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"doudizhu_server/internal/platform"
	"doudizhu_server/internal/store"
)

// StoreBridge implements platform.Bridge directly on top of the durable JSON Store
// so standalone multiplayer deployments share one unified, crash-safe bean ledger
// across match settlements, daily sign-in, tasks, shop, relief beans, and puzzles.
type StoreBridge struct {
	mu        sync.Mutex
	st        *store.Store
	secret    string
	committed map[string]int64
}

func NewStoreBridge(st *store.Store, ticketSecret string) *StoreBridge {
	return &StoreBridge{
		st:        st,
		secret:    ticketSecret,
		committed: make(map[string]int64),
	}
}

func (b *StoreBridge) LoadBeans(_ context.Context, playerID uint64) (int64, error) {
	return b.st.GetPlayer(playerID).Beans, nil
}

func (b *StoreBridge) CommitSettlement(_ context.Context, req platform.SettlementCommit) (int64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if prev, dup := b.committed[req.IdempotencyKey]; dup {
		return prev, nil
	}
	cur := b.st.GetPlayer(req.PlayerID).Beans
	next := cur + req.DeltaBeans
	if next < 0 {
		next = 0
	}
	b.st.SyncPlayerIdentity(req.PlayerID, "", "", "", next)
	b.committed[req.IdempotencyKey] = next
	return next, nil
}

func (b *StoreBridge) IssueTicket(playerID uint64, tableID uint64, ttl time.Duration) string {
	payload := fmt.Sprintf("%d:%d:%d", playerID, tableID, time.Now().Add(ttl).Unix())
	if b.secret == "" {
		return payload + ":dev"
	}
	mac := hmac.New(sha256.New, []byte(b.secret))
	_, _ = mac.Write([]byte(payload))
	return payload + ":" + hex.EncodeToString(mac.Sum(nil))
}

func (b *StoreBridge) VerifyTicket(ticket string, playerID uint64, tableID uint64) error {
	if b.secret == "" {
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
	if err != nil || time.Now().Unix() > exp {
		return errors.New("ticket expired")
	}
	payload := fmt.Sprintf("%d:%d:%d", pid, tid, exp)
	mac := hmac.New(sha256.New, []byte(b.secret))
	_, _ = mac.Write([]byte(payload))
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(parts[3])) {
		return errors.New("ticket signature mismatch")
	}
	return nil
}
