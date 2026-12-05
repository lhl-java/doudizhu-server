package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"doudizhu_server/internal/codec"
	"doudizhu_server/internal/platform"
	"doudizhu_server/internal/store"
	"doudizhu_server/internal/table"
	"doudizhu_server/pb"

	"google.golang.org/protobuf/proto"
)

type Config struct {
	HTTPAddr      string
	TCPAddr       string
	WSAddr        string
	PublicTCPHost string
	PublicWSURL   string
	StaticArtDir  string
	TickInterval  time.Duration
}

type Server struct {
	cfg     Config
	bridge  platform.Bridge
	manager *table.Manager

	httpLn net.Listener
	tcpLn  net.Listener
	wsLn   net.Listener

	httpSrv *http.Server
	wsSrv   *http.Server
	stopCh  chan struct{}
	wg      sync.WaitGroup
}

func New(cfg Config, bridge platform.Bridge) *Server {
	return NewWithStore(cfg, bridge, nil)
}

func NewWithStore(cfg Config, bridge platform.Bridge, st *store.Store) *Server {
	if cfg.HTTPAddr == "" {
		cfg.HTTPAddr = ":18082"
	}
	if cfg.TCPAddr == "" {
		cfg.TCPAddr = ":19200"
	}
	if cfg.WSAddr == "" {
		cfg.WSAddr = ":19201"
	}
	if cfg.TickInterval <= 0 {
		cfg.TickInterval = 200 * time.Millisecond
	}
	return &Server{
		cfg:     cfg,
		bridge:  bridge,
		manager: table.NewManagerWithStore(bridge, st),
		stopCh:  make(chan struct{}),
	}
}

func (s *Server) Manager() *table.Manager { return s.manager }

func (s *Server) Start() error {
	var err error
	if s.httpLn, err = net.Listen("tcp", s.cfg.HTTPAddr); err != nil {
		return err
	}
	if s.tcpLn, err = net.Listen("tcp", s.cfg.TCPAddr); err != nil {
		_ = s.httpLn.Close()
		return err
	}
	if s.wsLn, err = net.Listen("tcp", s.cfg.WSAddr); err != nil {
		_ = s.httpLn.Close()
		_ = s.tcpLn.Close()
		return err
	}

	httpMux := http.NewServeMux()
	httpMux.HandleFunc("/healthz", s.withCORS(s.handleHealth))
	httpMux.HandleFunc("/api/ddz/tiers", s.withCORS(s.handleTiers))
	httpMux.HandleFunc("/api/ddz/tables", s.withCORS(s.handleTables))
	httpMux.HandleFunc("/api/ddz/profile", s.withCORS(s.handleProfile))
	httpMux.HandleFunc("/api/ddz/leaderboard", s.withCORS(s.handleLeaderboard))
	httpMux.HandleFunc("/api/ddz/signin", s.withCORS(s.handleSignIn))
	httpMux.HandleFunc("/api/ddz/relief", s.withCORS(s.handleRelief))
	httpMux.HandleFunc("/api/ddz/tasks", s.withCORS(s.handleTasks))
	httpMux.HandleFunc("/api/ddz/tasks/claim", s.withCORS(s.handleTaskClaim))
	httpMux.HandleFunc("/api/ddz/shop", s.withCORS(s.handleShop))
	httpMux.HandleFunc("/api/ddz/shop/buy", s.withCORS(s.handleShopBuy))
	httpMux.HandleFunc("/api/ddz/shop/redeem-ticket", s.withCORS(s.handleShopRedeemTicket))
	httpMux.HandleFunc("/api/ddz/cosmetic/equip", s.withCORS(s.handleCosmeticEquip))
	httpMux.HandleFunc("/api/ddz/journey", s.withCORS(s.handleJourney))
	httpMux.HandleFunc("/api/ddz/journey/claim", s.withCORS(s.handleJourneyClaim))
	httpMux.HandleFunc("/api/ddz/rewarded-bonus", s.withCORS(s.handleRewardedBonus))
	httpMux.HandleFunc("/api/ddz/monetization/unlock", s.withCORS(s.handleMonetizationUnlock))
	httpMux.HandleFunc("/api/ddz/puzzles", s.withCORS(s.handlePuzzles))
	httpMux.HandleFunc("/api/ddz/tournaments", s.withCORS(s.handleTournaments))
	httpMux.HandleFunc("/api/ddz/tournament/join", s.withCORS(s.handleTournamentJoin))
	httpMux.HandleFunc("/api/ddz/tournament/advance", s.withCORS(s.handleTournamentAdvance))
	httpMux.HandleFunc("/api/ddz/tournament/cashout", s.withCORS(s.handleTournamentCashout))
	httpMux.HandleFunc("/api/ddz/jj-cup/state", s.withCORS(s.handleJJCupState))
	httpMux.HandleFunc("/api/ddz/jj-cup/join", s.withCORS(s.handleJJCupJoin))
	httpMux.HandleFunc("/api/ddz/jj-cup/next", s.withCORS(s.handleJJCupNext))
	httpMux.HandleFunc("/api/ddz/replays", s.withCORS(s.handleReplays))
	httpMux.HandleFunc("/api/ddz/spectate", s.withCORS(s.handleSpectate))
	httpMux.HandleFunc("/api/ddz/match/join", s.withCORS(s.handleMatchJoin))
	httpMux.HandleFunc("/api/ddz/friend/create", s.withCORS(s.handleFriendCreate))
	httpMux.HandleFunc("/api/ddz/friend/join", s.withCORS(s.handleFriendJoin))
	if s.cfg.StaticArtDir != "" {
		fs := http.StripPrefix("/art/", http.FileServer(http.Dir(s.cfg.StaticArtDir)))
		httpMux.HandleFunc("/art/", s.withCORS(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "public, max-age=3600")
			fs.ServeHTTP(w, r)
		}))
	}
	s.httpSrv = &http.Server{Handler: httpMux, ReadHeaderTimeout: 10 * time.Second}

	wsMux := http.NewServeMux()
	wsMux.HandleFunc("/ws", s.handleWebSocket)
	wsMux.HandleFunc("/healthz", s.withCORS(s.handleHealth))
	s.wsSrv = &http.Server{Handler: wsMux, ReadHeaderTimeout: 10 * time.Second}

	s.wg.Add(4)
	go func() {
		defer s.wg.Done()
		if err := s.httpSrv.Serve(s.httpLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[ddz-http] serve error: %v", err)
		}
	}()
	go func() {
		defer s.wg.Done()
		if err := s.wsSrv.Serve(s.wsLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[ddz-ws] serve error: %v", err)
		}
	}()
	go func() {
		defer s.wg.Done()
		s.acceptTCP()
	}()
	go func() {
		defer s.wg.Done()
		ticker := time.NewTicker(s.cfg.TickInterval)
		defer ticker.Stop()
		for {
			select {
			case <-s.stopCh:
				return
			case now := <-ticker.C:
				s.manager.TickAll(context.Background(), now)
			}
		}
	}()

	log.Printf("[ddz-battle] started HTTP=%s TCP=%s WS=%s/ws",
		s.httpLn.Addr().String(), s.tcpLn.Addr().String(), s.wsLn.Addr().String())
	return nil
}

func (s *Server) HTTPAddr() string { return s.httpLn.Addr().String() }
func (s *Server) TCPAddr() string  { return s.tcpLn.Addr().String() }
func (s *Server) WSAddr() string   { return s.wsLn.Addr().String() }

func (s *Server) Close() error {
	select {
	case <-s.stopCh:
	default:
		close(s.stopCh)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if s.httpSrv != nil {
		_ = s.httpSrv.Shutdown(ctx)
	}
	if s.wsSrv != nil {
		_ = s.wsSrv.Shutdown(ctx)
	}
	if s.tcpLn != nil {
		_ = s.tcpLn.Close()
	}
	s.wg.Wait()
	return nil
}

func (s *Server) withCORS(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next(w, r)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"service": "ddz-battle",
		"time_ms": time.Now().UnixMilli(),
	})
}

func (s *Server) handleTiers(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"tiers": s.manager.ListTiers()})
}

func (s *Server) handleTables(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"tables": s.manager.ListActiveTables()})
}

func (s *Server) handleProfile(w http.ResponseWriter, r *http.Request) {
	pid, err := strconv.ParseUint(r.URL.Query().Get("player_id"), 10, 64)
	if err != nil || pid == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid player_id"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "profile": s.manager.GetProfile(r.Context(), pid)})
}

func (s *Server) handleLeaderboard(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "entries": s.manager.Leaderboard(20)})
}

func (s *Server) handleSignIn(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID uint64 `json:"player_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid player_id"})
		return
	}
	streak, reward, prof, err := s.manager.Store().ClaimSignIn(req.PlayerID, time.Now())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "err": err.Error(), "streak": streak, "profile": prof})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "streak": streak, "reward_beans": reward, "profile": prof})
}

func (s *Server) handleRelief(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID uint64 `json:"player_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid player_id"})
		return
	}
	grant, rem, prof, err := s.manager.Store().ClaimRelief(req.PlayerID, time.Now())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "err": err.Error(), "profile": prof})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "grant_beans": grant, "remaining_today": rem, "profile": prof})
}

func (s *Server) handleTasks(w http.ResponseWriter, r *http.Request) {
	pid, err := strconv.ParseUint(r.URL.Query().Get("player_id"), 10, 64)
	if err != nil || pid == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid player_id"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "tasks": s.manager.Store().ListTasks(pid, time.Now())})
}

func (s *Server) handleTaskClaim(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID uint64 `json:"player_id"`
		TaskID   string `json:"task_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 || req.TaskID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid request"})
		return
	}
	reward, prof, err := s.manager.Store().ClaimTask(req.PlayerID, req.TaskID, time.Now())
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "err": err.Error(), "profile": prof})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "reward_beans": reward, "profile": prof})
}

func (s *Server) handleShop(w http.ResponseWriter, r *http.Request) {
	pid, err := strconv.ParseUint(r.URL.Query().Get("player_id"), 10, 64)
	if err != nil || pid == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid player_id"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "items": s.manager.Store().ListShop(pid)})
}

func (s *Server) handleShopBuy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID uint64 `json:"player_id"`
		ItemID   string `json:"item_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 || req.ItemID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid request"})
		return
	}
	item, prof, err := s.manager.Store().BuyShopItem(req.PlayerID, req.ItemID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "err": err.Error(), "item": item, "profile": prof})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": item, "profile": prof})
}

func (s *Server) handleShopRedeemTicket(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID uint64 `json:"player_id"`
		ItemID   string `json:"item_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 || req.ItemID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid request"})
		return
	}
	item, prof, err := s.manager.Store().RedeemShopWithTickets(req.PlayerID, req.ItemID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "err": err.Error(), "item": item, "profile": prof})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": item, "profile": prof})
}

func (s *Server) handleCosmeticEquip(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID uint64 `json:"player_id"`
		Kind     string `json:"kind"`
		TargetID string `json:"target_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 || req.Kind == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid request"})
		return
	}
	prof, err := s.manager.Store().EquipCosmetic(req.PlayerID, req.Kind, req.TargetID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "err": err.Error(), "profile": prof})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "profile": prof})
}

func (s *Server) handleJourney(w http.ResponseWriter, r *http.Request) {
	pid, err := strconv.ParseUint(r.URL.Query().Get("player_id"), 10, 64)
	if err != nil || pid == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid player_id"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "journey": s.manager.Store().GetJourneyPass(pid)})
}

func (s *Server) handleJourneyClaim(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID uint64 `json:"player_id"`
		Tier     int    `json:"tier"`
		Track    string `json:"track"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 || req.Tier <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid request"})
		return
	}
	beans, granted, state, prof, err := s.manager.Store().ClaimJourneyMilestone(req.PlayerID, req.Tier, req.Track)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "err": err.Error(), "profile": prof})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"reward_beans": beans,
		"granted_item": granted,
		"journey":      state,
		"profile":      prof,
	})
}

func (s *Server) handleRewardedBonus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID    uint64 `json:"player_id"`
		Placement   string `json:"placement"`
		AdCompleted bool   `json:"ad_completed"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid player_id"})
		return
	}
	beans, skipped, prof, err := s.manager.Store().ClaimVoluntaryRewardedBonus(req.PlayerID, req.Placement, req.AdCompleted)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "err": err.Error(), "skipped_ad": skipped, "profile": prof})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "reward_beans": beans, "skipped_ad": skipped, "profile": prof})
}

func (s *Server) handleMonetizationUnlock(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID     uint64 `json:"player_id"`
		ProductID    string `json:"product_id"`
		Channel      string `json:"channel"`
		ReceiptToken string `json:"receipt_token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 || req.ProductID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid request"})
		return
	}
	item, prof, err := s.manager.Store().UnlockPlatformProduct(req.PlayerID, req.ProductID, req.Channel, req.ReceiptToken)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "err": err.Error(), "item": item, "profile": prof})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": item, "profile": prof})
}

func (s *Server) handlePuzzles(w http.ResponseWriter, r *http.Request) {
	pid, _ := strconv.ParseUint(r.URL.Query().Get("player_id"), 10, 64)
	tcpAddr, wsURL := s.endpoints()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"puzzles":  s.manager.ListPuzzles(pid),
		"tcp_addr": tcpAddr,
		"ws_url":   wsURL,
	})
}

func (s *Server) handleTournaments(w http.ResponseWriter, r *http.Request) {
	pid, _ := strconv.ParseUint(r.URL.Query().Get("player_id"), 10, 64)
	tcpAddr, wsURL := s.endpoints()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"tournaments": s.manager.ListTournaments(),
		"champions":   s.manager.ListTournamentChampions(),
		"active_run":  s.manager.GetActiveTournamentRun(pid),
		"tcp_addr":    tcpAddr,
		"ws_url":      wsURL,
	})
}

func (s *Server) handleTournamentJoin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID     uint64 `json:"player_id"`
		TournamentID string `json:"tournament_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 || req.TournamentID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid player_id or tournament_id"})
		return
	}
	tableID, ticket, td, run, err := s.manager.JoinTournament(r.Context(), req.PlayerID, req.TournamentID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": err.Error()})
		return
	}
	tcpAddr, wsURL := s.endpoints()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"table_id":      tableID,
		"ticket":        ticket,
		"tournament_id": td.ID,
		"tournament":    td,
		"run":           run,
		"tcp_addr":      tcpAddr,
		"ws_url":        wsURL,
	})
}

func (s *Server) handleTournamentAdvance(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID uint64 `json:"player_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid player_id"})
		return
	}
	tableID, ticket, td, run, err := s.manager.AdvanceTournament(req.PlayerID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": err.Error()})
		return
	}
	tcpAddr, wsURL := s.endpoints()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"table_id":      tableID,
		"ticket":        ticket,
		"tournament_id": td.ID,
		"tournament":    td,
		"run":           run,
		"tcp_addr":      tcpAddr,
		"ws_url":        wsURL,
	})
}

func (s *Server) handleTournamentCashout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID uint64 `json:"player_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid player_id"})
		return
	}
	beans, tickets, masterPts, prof, err := s.manager.CashoutTournament(r.Context(), req.PlayerID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "err": err.Error(), "profile": prof})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"reward_beans":   beans,
		"reward_tickets": tickets,
		"master_points":  masterPts,
		"profile":        prof,
	})
}

func (s *Server) handleJJCupState(w http.ResponseWriter, r *http.Request) {
	pid, _ := strconv.ParseUint(r.URL.Query().Get("player_id"), 10, 64)
	tcpAddr, wsURL := s.endpoints()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"cups":       s.manager.ListJJCups(),
		"champions":  s.manager.ListJJCupChampions(),
		"active_run": s.manager.GetActiveJJCupRun(pid),
		"tcp_addr":   tcpAddr,
		"ws_url":     wsURL,
	})
}

func (s *Server) handleJJCupJoin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID uint64 `json:"player_id"`
		Nickname string `json:"nickname"`
		CupID    string `json:"cup_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 || req.CupID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid player_id or cup_id"})
		return
	}
	tableID, ticket, def, run, err := s.manager.JoinJJCup(r.Context(), req.PlayerID, req.Nickname, req.CupID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": err.Error()})
		return
	}
	tcpAddr, wsURL := s.endpoints()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"table_id": tableID,
		"ticket":   ticket,
		"cup_id":   def.ID,
		"cup":      def,
		"run":      run,
		"tcp_addr": tcpAddr,
		"ws_url":   wsURL,
	})
}

func (s *Server) handleJJCupNext(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID uint64 `json:"player_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid player_id"})
		return
	}
	tableID, ticket, def, run, err := s.manager.NextJJCupHand(req.PlayerID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": err.Error()})
		return
	}
	tcpAddr, wsURL := s.endpoints()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"table_id": tableID,
		"ticket":   ticket,
		"cup_id":   def.ID,
		"cup":      def,
		"run":      run,
		"tcp_addr": tcpAddr,
		"ws_url":   wsURL,
	})
}

func (s *Server) handleReplays(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "replays": s.manager.Store().ListReplays(limit)})
}

func (s *Server) handleSpectate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID uint64 `json:"player_id"`
		TableID  uint64 `json:"table_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 || req.TableID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid player_id or table_id"})
		return
	}
	tableID, ticket, err := s.manager.IssueSpectateTicket(req.PlayerID, req.TableID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "err": err.Error()})
		return
	}
	tcpAddr, wsURL := s.endpoints()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"table_id":     tableID,
		"ticket":       ticket,
		"is_spectator": true,
		"tcp_addr":     tcpAddr,
		"ws_url":       wsURL,
	})
}

func normalizeAdvertiseAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if host == "" || host == "::" || host == "0.0.0.0" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

func (s *Server) endpoints() (string, string) {
	tcpHost := s.cfg.PublicTCPHost
	if tcpHost == "" && s.tcpLn != nil {
		tcpHost = normalizeAdvertiseAddr(s.tcpLn.Addr().String())
	}
	wsURL := s.cfg.PublicWSURL
	if wsURL == "" && s.wsLn != nil {
		wsURL = "ws://" + normalizeAdvertiseAddr(s.wsLn.Addr().String()) + "/ws"
	}
	return tcpHost, wsURL
}

func (s *Server) handleMatchJoin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID uint64 `json:"player_id"`
		TierID   uint32 `json:"tier_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid player_id"})
		return
	}
	tableID, ticket, err := s.manager.MatchOrCreateClassic(req.PlayerID, req.TierID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": err.Error()})
		return
	}
	tcpAddr, wsURL := s.endpoints()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"table_id": tableID,
		"ticket":   ticket,
		"tcp_addr": tcpAddr,
		"ws_url":   wsURL,
	})
}

func (s *Server) handleFriendCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID  uint64 `json:"player_id"`
		BaseScore int64  `json:"base_score"`
		Mode      string `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid player_id"})
		return
	}
	tableID, code, ticket, err := s.manager.CreateFriendRoomWithMode(req.PlayerID, req.BaseScore, req.Mode)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": err.Error()})
		return
	}
	tcpAddr, wsURL := s.endpoints()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"table_id":  tableID,
		"room_code": code,
		"ticket":    ticket,
		"tcp_addr":  tcpAddr,
		"ws_url":    wsURL,
	})
}

func (s *Server) handleFriendJoin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		PlayerID uint64 `json:"player_id"`
		RoomCode string `json:"room_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlayerID == 0 || req.RoomCode == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "err": "invalid player_id or room_code"})
		return
	}
	tableID, ticket, err := s.manager.LookupFriendRoom(req.PlayerID, req.RoomCode)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "err": err.Error()})
		return
	}
	tcpAddr, wsURL := s.endpoints()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"table_id":  tableID,
		"room_code": req.RoomCode,
		"ticket":    ticket,
		"tcp_addr":  tcpAddr,
		"ws_url":    wsURL,
	})
}

func (s *Server) acceptTCP() {
	for {
		conn, err := s.tcpLn.Accept()
		if err != nil {
			return
		}
		go s.serveTCPConn(conn)
	}
}

type tcpSink struct {
	conn net.Conn
	mu   sync.Mutex
}

func (t *tcpSink) Send(msg proto.Message) error {
	raw, err := codec.EncodeMessage(msg)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	_, err = t.conn.Write(raw)
	return err
}

func (s *Server) serveTCPConn(conn net.Conn) {
	defer conn.Close()
	sink := &tcpSink{conn: conn}
	sess := &connSession{srv: s, sink: sink}
	defer sess.onClose()

	for {
		frame, err := codec.ReadStreamFrame(conn)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				log.Printf("[ddz-tcp] read error: %v", err)
			}
			return
		}
		sess.dispatch(context.Background(), frame)
	}
}

type wsSink struct {
	ws *codec.WSConn
}

func (w *wsSink) Send(msg proto.Message) error {
	raw, err := codec.EncodeMessage(msg)
	if err != nil {
		return err
	}
	return w.ws.WriteBinaryMessage(raw)
}

func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	wsConn, err := codec.UpgradeWebSocket(w, r)
	if err != nil {
		return
	}
	defer wsConn.Close()
	sink := &wsSink{ws: wsConn}
	sess := &connSession{srv: s, sink: sink}
	defer sess.onClose()

	for {
		raw, err := wsConn.ReadBinaryMessage()
		if err != nil {
			return
		}
		frame, _, err := codec.DecodeFrameBytes(raw)
		if err != nil {
			_ = sink.Send(&pb.ErrorNotify{Code: 400, Message: err.Error()})
			continue
		}
		sess.dispatch(r.Context(), frame)
	}
}

type connSession struct {
	srv         *Server
	sink        table.ClientSink
	playerID    uint64
	isSpectator bool
	tbl         *table.Table
}

func (c *connSession) onClose() {
	if c.tbl != nil && c.playerID != 0 {
		c.srv.manager.Disconnect(c.tbl, c.playerID, c.sink, c.isSpectator)
	}
}

func (c *connSession) dispatch(ctx context.Context, frame codec.Frame) {
	switch frame.TypeName {
	case "doudizhu.PingReq":
		var req pb.PingReq
		if err := proto.Unmarshal(frame.Payload, &req); err != nil {
			return
		}
		_ = c.sink.Send(&pb.PongResp{
			ClientUnixMs: req.GetClientUnixMs(),
			ServerUnixMs: time.Now().UnixMilli(),
		})

	case "doudizhu.EnterTableReq":
		var req pb.EnterTableReq
		if err := proto.Unmarshal(frame.Payload, &req); err != nil {
			_ = c.sink.Send(&pb.EnterTableResp{Ok: false, ErrMsg: err.Error()})
			return
		}
		tbl, seatIdx, snap, err := c.srv.manager.EnterTable(ctx, &req, c.sink)
		if err != nil {
			_ = c.sink.Send(&pb.EnterTableResp{Ok: false, ErrMsg: err.Error()})
			return
		}
		c.tbl = tbl
		c.playerID = req.GetPlayerId()
		c.isSpectator = req.GetIsSpectator()
		_ = c.sink.Send(&pb.EnterTableResp{
			Ok:          true,
			TableId:     tbl.ID,
			SeatIndex:   seatIdx,
			Snapshot:    snap,
			IsSpectator: c.isSpectator,
		})
		if !c.isSpectator {
			tbl.TryStartIfReady()
		}

	case "doudizhu.StartPuzzleReq":
		var req pb.StartPuzzleReq
		if err := proto.Unmarshal(frame.Payload, &req); err != nil {
			_ = c.sink.Send(&pb.EnterTableResp{Ok: false, ErrMsg: err.Error()})
			return
		}
		tbl, seatIdx, snap, err := c.srv.manager.StartPuzzle(ctx, &req, c.sink)
		if err != nil {
			_ = c.sink.Send(&pb.EnterTableResp{Ok: false, ErrMsg: err.Error()})
			return
		}
		c.tbl = tbl
		c.playerID = req.GetPlayerId()
		c.isSpectator = false
		_ = c.sink.Send(&pb.EnterTableResp{
			Ok:        true,
			TableId:   tbl.ID,
			SeatIndex: seatIdx,
			Snapshot:  snap,
		})

	case "doudizhu.OpenHandReq":
		if c.tbl == nil || c.isSpectator {
			return
		}
		if err := c.tbl.HandleOpenHand(c.playerID); err != nil {
			_ = c.sink.Send(&pb.ErrorNotify{Code: 400, Message: err.Error()})
		}

	case "doudizhu.UndoPuzzleMoveReq":
		if c.tbl == nil || c.isSpectator {
			return
		}
		resp, err := c.tbl.HandleUndoPuzzleMove(c.playerID)
		if err != nil {
			_ = c.sink.Send(&pb.ErrorNotify{Code: 500, Message: err.Error()})
			return
		}
		_ = c.sink.Send(resp)

	case "doudizhu.ReadyReq":
		if c.tbl == nil || c.isSpectator {
			return
		}
		var req pb.ReadyReq
		if err := proto.Unmarshal(frame.Payload, &req); err != nil {
			return
		}
		if err := c.tbl.SetReady(c.playerID, req.GetReady()); err != nil {
			_ = c.sink.Send(&pb.ErrorNotify{Code: 400, Message: err.Error()})
		}

	case "doudizhu.LeaveTableReq":
		if c.tbl == nil {
			return
		}
		if err := c.srv.manager.LeaveTable(c.tbl, c.playerID, c.sink, c.isSpectator); err != nil {
			_ = c.sink.Send(&pb.ErrorNotify{Code: 400, Message: err.Error()})
			return
		}
		c.tbl = nil
		c.isSpectator = false

	case "doudizhu.ToggleTrusteeshipReq":
		if c.tbl == nil || c.isSpectator {
			return
		}
		var req pb.ToggleTrusteeshipReq
		if err := proto.Unmarshal(frame.Payload, &req); err != nil {
			return
		}
		if err := c.tbl.SetTrusteeship(c.playerID, req.GetEnabled()); err != nil {
			_ = c.sink.Send(&pb.ErrorNotify{Code: 400, Message: err.Error()})
		}

	case "doudizhu.FillBotsReq":
		if c.tbl == nil || c.isSpectator {
			return
		}
		if err := c.srv.manager.FillBots(c.tbl); err != nil {
			_ = c.sink.Send(&pb.ErrorNotify{Code: 400, Message: err.Error()})
		}

	case "doudizhu.UpdateCosmeticReq":
		if c.tbl == nil || c.isSpectator {
			return
		}
		var req pb.UpdateCosmeticReq
		if err := proto.Unmarshal(frame.Payload, &req); err != nil {
			return
		}
		if err := c.tbl.UpdateCosmetic(c.playerID, req.GetCharacterId(), req.GetCostumeId()); err != nil {
			_ = c.sink.Send(&pb.ErrorNotify{Code: 400, Message: err.Error()})
		}

	case "doudizhu.ChatReq":
		if c.tbl == nil || c.isSpectator {
			return
		}
		var req pb.ChatReq
		if err := proto.Unmarshal(frame.Payload, &req); err != nil {
			return
		}
		if err := c.tbl.HandleChat(c.playerID, &req); err != nil {
			_ = c.sink.Send(&pb.ErrorNotify{Code: 400, Message: err.Error()})
		}

	case "doudizhu.BidReq":
		if c.tbl == nil || c.isSpectator {
			return
		}
		var req pb.BidReq
		if err := proto.Unmarshal(frame.Payload, &req); err != nil {
			return
		}
		if err := c.tbl.HandleBid(c.playerID, req.GetScore()); err != nil {
			_ = c.sink.Send(&pb.ErrorNotify{Code: 400, Message: err.Error()})
		}

	case "doudizhu.SwapThreeReq":
		if c.tbl == nil || c.isSpectator {
			return
		}
		var req pb.SwapThreeReq
		if err := proto.Unmarshal(frame.Payload, &req); err != nil {
			return
		}
		if err := c.tbl.HandleSwapThree(c.playerID, req.GetCards()); err != nil {
			_ = c.sink.Send(&pb.ErrorNotify{Code: 400, Message: err.Error()})
		}

	case "doudizhu.DoubleReq":
		if c.tbl == nil || c.isSpectator {
			return
		}
		var req pb.DoubleReq
		if err := proto.Unmarshal(frame.Payload, &req); err != nil {
			return
		}
		if err := c.tbl.HandleDouble(c.playerID, req.GetChoice()); err != nil {
			_ = c.sink.Send(&pb.ErrorNotify{Code: 400, Message: err.Error()})
		}

	case "doudizhu.PlayCardsReq":
		if c.tbl == nil || c.isSpectator {
			return
		}
		var req pb.PlayCardsReq
		if err := proto.Unmarshal(frame.Payload, &req); err != nil {
			return
		}
		resp, err := c.tbl.HandlePlay(ctx, c.playerID, &req)
		if err != nil {
			_ = c.sink.Send(&pb.ErrorNotify{Code: 500, Message: err.Error()})
			return
		}
		_ = c.sink.Send(resp)

	default:
		_ = c.sink.Send(&pb.ErrorNotify{Code: 404, Message: "unknown message type: " + frame.TypeName})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
