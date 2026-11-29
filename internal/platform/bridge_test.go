package platform

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestXuanmingHTTPBridgeAndHMACTickets(t *testing.T) {
	var settledCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Internal-Key") != "secret-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/internal/doudizhu/balance":
			_ = json.NewEncoder(w).Encode(map[string]any{"beans": 12500})
		case "/internal/doudizhu/settle":
			settledCount++
			var req SettlementCommit
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(map[string]any{"final_beans": req.FinalBeans})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	bridge := NewXuanmingHTTPBridge(srv.URL, "secret-key", "hmac-prod-secret")
	beans, err := bridge.LoadBeans(context.Background(), 777)
	if err != nil || beans != 12500 {
		t.Fatalf("LoadBeans = (%d, %v), want (12500, nil)", beans, err)
	}

	finalBeans, err := bridge.CommitSettlement(context.Background(), SettlementCommit{
		IdempotencyKey: "ddz:10001:r1:p777",
		TableID:        10001,
		RoundNo:        1,
		PlayerID:       777,
		DeltaBeans:     600,
		FinalBeans:     13100,
		Reason:         "doudizhu_round_settle",
	})
	if err != nil || finalBeans != 13100 || settledCount != 1 {
		t.Fatalf("CommitSettlement = (%d, %v, count=%d)", finalBeans, err, settledCount)
	}

	// Ticket signing, validation, tampering & mismatch checks
	ticket := bridge.IssueTicket(777, 10001, 5*time.Minute)
	if err := bridge.VerifyTicket(ticket, 777, 10001); err != nil {
		t.Fatalf("valid ticket rejected: %v", err)
	}
	if err := bridge.VerifyTicket(ticket, 888, 10001); err == nil {
		t.Fatal("wrong player ticket must be rejected")
	}
	if err := bridge.VerifyTicket(ticket+"0", 777, 10001); err == nil {
		t.Fatal("tampered ticket must be rejected")
	}
	expired := bridge.IssueTicket(777, 10001, -5*time.Second)
	if err := bridge.VerifyTicket(expired, 777, 10001); err == nil {
		t.Fatal("expired ticket must be rejected")
	}
}
