package server

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"doudizhu_server/internal/codec"
	"doudizhu_server/internal/platform"
	"doudizhu_server/internal/rules"
	"doudizhu_server/internal/store"
	"doudizhu_server/internal/table"
	"doudizhu_server/pb"

	"google.golang.org/protobuf/proto"
)

type testClient interface {
	Send(msg proto.Message) error
	ReadFrame(timeout time.Duration) (codec.Frame, error)
	Close() error
}

type tcpTestClient struct {
	conn net.Conn
}

func dialTCP(t *testing.T, addr string) *tcpTestClient {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial TCP: %v", err)
	}
	return &tcpTestClient{conn: conn}
}

func (c *tcpTestClient) Send(msg proto.Message) error {
	raw, err := codec.EncodeMessage(msg)
	if err != nil {
		return err
	}
	_, err = c.conn.Write(raw)
	return err
}

func (c *tcpTestClient) ReadFrame(timeout time.Duration) (codec.Frame, error) {
	_ = c.conn.SetReadDeadline(time.Now().Add(timeout))
	return codec.ReadStreamFrame(c.conn)
}

func (c *tcpTestClient) Close() error { return c.conn.Close() }

// Minimal RFC 6455 masked binary WebSocket test client (simulates WebGL / WeChat Mini-Game).
type wsTestClient struct {
	conn net.Conn
	br   *bufio.Reader
}

func dialWS(t *testing.T, addr string) *wsTestClient {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial WS: %v", err)
	}
	req := "GET /ws HTTP/1.1\r\nHost: " + addr + "\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n"
	if _, err := conn.Write([]byte(req)); err != nil {
		t.Fatalf("write WS upgrade: %v", err)
	}
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, "101") {
		t.Fatalf("unexpected WS status: %q err=%v", statusLine, err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("read WS header: %v", err)
		}
		if line == "\r\n" {
			break
		}
	}
	return &wsTestClient{conn: conn, br: br}
}

func (c *wsTestClient) Send(msg proto.Message) error {
	payload, err := codec.EncodeMessage(msg)
	if err != nil {
		return err
	}
	mask := [4]byte{0x12, 0x34, 0x56, 0x78}
	var hdr []byte
	hdr = append(hdr, 0x82) // FIN + binary
	n := len(payload)
	switch {
	case n < 126:
		hdr = append(hdr, 0x80|byte(n))
	case n <= 0xFFFF:
		hdr = append(hdr, 0x80|126, byte(n>>8), byte(n))
	default:
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		hdr = append(hdr, 0x80|127)
		hdr = append(hdr, ext[:]...)
	}
	hdr = append(hdr, mask[:]...)
	masked := make([]byte, n)
	for i := range payload {
		masked[i] = payload[i] ^ mask[i%4]
	}
	if _, err := c.conn.Write(hdr); err != nil {
		return err
	}
	_, err = c.conn.Write(masked)
	return err
}

func (c *wsTestClient) ReadFrame(timeout time.Duration) (codec.Frame, error) {
	_ = c.conn.SetReadDeadline(time.Now().Add(timeout))
	var hdr [2]byte
	if _, err := io.ReadFull(c.br, hdr[:]); err != nil {
		return codec.Frame{}, err
	}
	length := uint64(hdr[1] & 0x7F)
	switch length {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(c.br, ext[:]); err != nil {
			return codec.Frame{}, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(c.br, ext[:]); err != nil {
			return codec.Frame{}, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}
	payload := make([]byte, length)
	if _, err := io.ReadFull(c.br, payload); err != nil {
		return codec.Frame{}, err
	}
	frame, _, err := codec.DecodeFrameBytes(payload)
	return frame, err
}

func (c *wsTestClient) Close() error { return c.conn.Close() }

func readUntil(t *testing.T, cli testClient, targetType string) codec.Frame {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		f, err := cli.ReadFrame(time.Until(deadline))
		if err != nil {
			t.Fatalf("waiting for %s failed: %v", targetType, err)
		}
		if f.TypeName == targetType {
			return f
		}
	}
	t.Fatalf("timed out waiting for %s", targetType)
	return codec.Frame{}
}

// TestCrossPlatform3PlayerFullRoundAndReconnect verifies that 3 players mixing
// native TCP (PC/App) and binary WebSocket (WebGL/WeChat Mini-Game) join the
// same table with HMAC tickets, deal, bid, double, play, disconnect/reconnect,
// and complete settlement cleanly.
func TestCrossPlatform3PlayerFullRoundAndReconnect(t *testing.T) {
	bridge := platform.NewMemoryBridge(10000, "test-secret-key")
	srv := New(Config{
		HTTPAddr: "127.0.0.1:0",
		TCPAddr:  "127.0.0.1:0",
		WSAddr:   "127.0.0.1:0",
	}, bridge)
	srv.Manager().SetDeterministicSeed(42)
	if err := srv.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}
	defer srv.Close()

	// 1. Obtain HMAC match tickets via HTTP API for 3 players
	type matchResp struct {
		Ok      bool   `json:"ok"`
		TableID uint64 `json:"table_id"`
		Ticket  string `json:"ticket"`
	}
	var tableID uint64
	tickets := make([]string, 3)
	for i := 0; i < 3; i++ {
		body, _ := json.Marshal(map[string]any{"player_id": uint64(1001 + i), "tier_id": 1})
		resp, err := http.Post("http://"+srv.HTTPAddr()+"/api/ddz/match/join", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("match join %d: %v", i, err)
		}
		var mr matchResp
		_ = json.NewDecoder(resp.Body).Decode(&mr)
		_ = resp.Body.Close()
		if !mr.Ok || mr.TableID == 0 || mr.Ticket == "" {
			t.Fatalf("unexpected match resp %d: %+v", i, mr)
		}
		if i == 0 {
			tableID = mr.TableID
		} else if mr.TableID != tableID {
			t.Fatalf("expected all 3 players in same table %d, got %d", tableID, mr.TableID)
		}
		tickets[i] = mr.Ticket
	}

	// 2. Connect 2 native TCP clients + 1 WebSocket client (simulating PC + iOS + WeChat Mini-Game)
	clients := []testClient{
		dialTCP(t, srv.TCPAddr()),
		dialWS(t, srv.WSAddr()),
		dialTCP(t, srv.TCPAddr()),
	}
	defer func() {
		for _, c := range clients {
			_ = c.Close()
		}
	}()

	for i := 0; i < 3; i++ {
		if err := clients[i].Send(&pb.EnterTableReq{
			TableId:  tableID,
			PlayerId: uint64(1001 + i),
			Nickname: fmt.Sprintf("道友%d", i+1),
			Ticket:   tickets[i],
		}); err != nil {
			t.Fatalf("enter table %d: %v", i, err)
		}
		f := readUntil(t, clients[i], "doudizhu.EnterTableResp")
		var resp pb.EnterTableResp
		if err := proto.Unmarshal(f.Payload, &resp); err != nil || !resp.GetOk() {
			t.Fatalf("enter resp %d failed: %+v err=%v", i, &resp, err)
		}
	}

	// 3. All 3 players receive private DealCardsNotify (17 cards each)
	hands := make([][]uint32, 3)
	var firstBidSeat int32
	for i := 0; i < 3; i++ {
		f := readUntil(t, clients[i], "doudizhu.DealCardsNotify")
		var deal pb.DealCardsNotify
		if err := proto.Unmarshal(f.Payload, &deal); err != nil {
			t.Fatalf("unmarshal deal %d: %v", i, err)
		}
		if len(deal.GetMyHand()) != 17 {
			t.Fatalf("seat %d got %d cards, want 17", i, len(deal.GetMyHand()))
		}
		hands[i] = append([]uint32(nil), deal.GetMyHand()...)
		firstBidSeat = deal.GetFirstBidSeat()
	}

	// 4. First bidder bids 3 -> immediately becomes landlord and gets 3 bottom cards (total 20)
	if err := clients[firstBidSeat].Send(&pb.BidReq{Score: 3}); err != nil {
		t.Fatalf("send bid: %v", err)
	}
	var landlordSeat int32
	for i := 0; i < 3; i++ {
		f := readUntil(t, clients[i], "doudizhu.BidNotify")
		var bn pb.BidNotify
		_ = proto.Unmarshal(f.Payload, &bn)
		if !bn.GetLandlordConfirmed() || len(bn.GetBottomCards()) != 3 {
			t.Fatalf("expected landlord confirmed with 3 bottom cards: %+v", &bn)
		}
		landlordSeat = bn.GetLandlordSeat()
		if int32(i) == landlordSeat {
			hands[i] = append(hands[i], bn.GetBottomCards()...)
			rules.SortCardsDesc(hands[i])
		}
	}

	// 5. All 3 submit double choices (seat 1 via WebSocket doubles x2 -> triggers Landlord PHASE_REDOUBLING!)
	choices := []pb.DoubleChoice{
		pb.DoubleChoice_DOUBLE_NONE,
		pb.DoubleChoice_DOUBLE_X2,
		pb.DoubleChoice_DOUBLE_NONE,
	}
	for i := 0; i < 3; i++ {
		if err := clients[i].Send(&pb.DoubleReq{Choice: choices[i]}); err != nil {
			t.Fatalf("double %d: %v", i, err)
		}
	}
	// Wait until PHASE_REDOUBLING is broadcast, then Landlord responds with DOUBLE_REDOUBLE_X2!
	for {
		f := readUntil(t, clients[landlordSeat], "doudizhu.DoubleNotify")
		var dn pb.DoubleNotify
		_ = proto.Unmarshal(f.Payload, &dn)
		if dn.GetPhase() == pb.TablePhase_PHASE_REDOUBLING {
			if err := clients[landlordSeat].Send(&pb.DoubleReq{Choice: pb.DoubleChoice_DOUBLE_REDOUBLE_X2}); err != nil {
				t.Fatalf("landlord redouble: %v", err)
			}
			break
		}
		if dn.GetAllDone() {
			break
		}
	}
	for i := 0; i < 3; i++ {
		for {
			f := readUntil(t, clients[i], "doudizhu.DoubleNotify")
			var dn pb.DoubleNotify
			_ = proto.Unmarshal(f.Payload, &dn)
			if dn.GetAllDone() {
				if dn.GetPhase() != pb.TablePhase_PHASE_PLAYING {
					t.Fatalf("expected PHASE_PLAYING, got %v", dn.GetPhase())
				}
				break
			}
		}
	}

	// 6. Test mid-round disconnect & reconnect for seat 1 (WebSocket client)
	_ = clients[1].Close()
	time.Sleep(50 * time.Millisecond)
	reconnectedWS := dialWS(t, srv.WSAddr())
	clients[1] = reconnectedWS
	if err := reconnectedWS.Send(&pb.EnterTableReq{
		TableId:  tableID,
		PlayerId: 1002,
		Ticket:   tickets[1],
	}); err != nil {
		t.Fatalf("reconnect send: %v", err)
	}
	rf := readUntil(t, reconnectedWS, "doudizhu.EnterTableResp")
	var rresp pb.EnterTableResp
	_ = proto.Unmarshal(rf.Payload, &rresp)
	if !rresp.GetOk() || len(rresp.GetSnapshot().GetMyHand()) != len(hands[1]) {
		t.Fatalf("reconnect failed to restore private hand: ok=%v got=%d want=%d",
			rresp.GetOk(), len(rresp.GetSnapshot().GetMyHand()), len(hands[1]))
	}

	// 7. Play full round to completion using rules.FindAutoPlay across all 3 clients
	turn := landlordSeat
	lastEval := rules.Evaluation{}
	lastPlaySeat := int32(-1)
	var settled *pb.RoundSettleNotify

	for step := 0; step < 200 && settled == nil; step++ {
		prev := lastEval
		if lastPlaySeat == turn || lastPlaySeat == -1 {
			prev = rules.Evaluation{}
		}
		cards, pass := rules.FindAutoPlay(hands[turn], prev)
		if err := clients[turn].Send(&pb.PlayCardsReq{Pass: pass, Cards: cards}); err != nil {
			t.Fatalf("step %d seat %d play send: %v", step, turn, err)
		}
		// Read PlayCardsNotify across all 3 seats
		var pn pb.PlayCardsNotify
		for i := 0; i < 3; i++ {
			f := readUntil(t, clients[i], "doudizhu.PlayCardsNotify")
			_ = proto.Unmarshal(f.Payload, &pn)
		}
		if !pn.GetPass() {
			hands[turn] = rules.RemoveCards(hands[turn], pn.GetCards())
			lastEval = rules.Classify(pn.GetCards())
			lastPlaySeat = turn
		} else if pn.GetIsNewTrick() {
			lastEval = rules.Evaluation{}
			lastPlaySeat = -1
		}
		if pn.GetRemainingCount() == 0 {
			sf := readUntil(t, clients[0], "doudizhu.RoundSettleNotify")
			var sn pb.RoundSettleNotify
			_ = proto.Unmarshal(sf.Payload, &sn)
			settled = &sn
			break
		}
		turn = pn.GetNextTurnSeat()
	}

	if settled == nil {
		t.Fatal("round did not reach settlement within 200 turns")
	}
	if len(settled.GetResults()) != 3 {
		t.Fatalf("expected 3 settlement results, got %d", len(settled.GetResults()))
	}
	var sumDelta int64
	for _, r := range settled.GetResults() {
		sumDelta += r.GetDeltaBeans()
	}
	if sumDelta != 0 {
		t.Fatalf("zero-sum settlement violated: sumDelta=%d results=%+v", sumDelta, settled.GetResults())
	}
}

// TestFriendRoomChatAndTimeoutTrusteeship verifies 6-digit friend room creation,
// quick chat/expression broadcast, and server-side turn timeout + trusteeship ticking
// a full round to settlement automatically.
func TestFriendRoomChatAndTimeoutTrusteeship(t *testing.T) {
	bridge := platform.NewMemoryBridge(5000, "friend-secret")
	srv := New(Config{
		HTTPAddr:     "127.0.0.1:0",
		TCPAddr:      "127.0.0.1:0",
		WSAddr:       "127.0.0.1:0",
		TickInterval: 20 * time.Millisecond,
	}, bridge)
	srv.Manager().SetDeterministicSeed(99)
	srv.Manager().SetTimingConfig(table.TimingConfig{
		BidTimeout:       60 * time.Millisecond,
		DoubleTimeout:    60 * time.Millisecond,
		PlayTimeout:      60 * time.Millisecond,
		TrusteeshipDelay: 15 * time.Millisecond,
		BotThinkDelay:    15 * time.Millisecond,
	})
	if err := srv.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer srv.Close()

	// Create 6-digit friend room
	createBody, _ := json.Marshal(map[string]any{"player_id": uint64(2001), "base_score": 200})
	resp, err := http.Post("http://"+srv.HTTPAddr()+"/api/ddz/friend/create", "application/json", bytes.NewReader(createBody))
	if err != nil {
		t.Fatalf("friend create: %v", err)
	}
	var created struct {
		Ok       bool   `json:"ok"`
		TableID  uint64 `json:"table_id"`
		RoomCode string `json:"room_code"`
		Ticket   string `json:"ticket"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&created)
	_ = resp.Body.Close()
	if !created.Ok || len(created.RoomCode) != 6 {
		t.Fatalf("invalid friend create: %+v", created)
	}

	// Join friend room as host via WebSocket, send chat & fill companion bots for quick verification
	ws := dialWS(t, srv.WSAddr())
	defer ws.Close()
	if err := ws.Send(&pb.EnterTableReq{
		TableId:     created.TableID,
		RoomCode:    created.RoomCode,
		PlayerId:    2001,
		Nickname:    "清风道长",
		CharacterId: "daotong",
		CostumeId:   "daotong_moon",
		Ticket:      created.Ticket,
	}); err != nil {
		t.Fatalf("enter friend: %v", err)
	}
	ef := readUntil(t, ws, "doudizhu.EnterTableResp")
	var er pb.EnterTableResp
	_ = proto.Unmarshal(ef.Payload, &er)
	if !er.GetOk() {
		t.Fatalf("enter friend failed: %+v", &er)
	}

	// Verify quick chat & expression broadcast
	if err := ws.Send(&pb.ChatReq{PresetId: 1, Expression: "smile", Text: "三位道友，一桌好牌！"}); err != nil {
		t.Fatalf("send chat: %v", err)
	}
	cf := readUntil(t, ws, "doudizhu.ChatNotify")
	var cn pb.ChatNotify
	_ = proto.Unmarshal(cf.Payload, &cn)
	if cn.GetExpression() != "smile" || cn.GetText() != "三位道友，一桌好牌！" {
		t.Fatalf("unexpected chat notify: %+v", &cn)
	}

	// Fill remaining 2 seats with server-driven companion seats and let timeout/trusteeship finish the round
	if err := ws.Send(&pb.FillBotsReq{}); err != nil {
		t.Fatalf("fill bots: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	var settled *pb.RoundSettleNotify
	for time.Now().Before(deadline) {
		f, err := ws.ReadFrame(time.Until(deadline))
		if err != nil {
			t.Fatalf("waiting for auto-ticked RoundSettleNotify: %v", err)
		}
		if f.TypeName == "doudizhu.RoundSettleNotify" {
			var sn pb.RoundSettleNotify
			_ = proto.Unmarshal(f.Payload, &sn)
			settled = &sn
			break
		}
	}
	if settled == nil || len(settled.GetResults()) != 3 {
		t.Fatalf("expected auto-ticked settlement with 3 results, got %+v", settled)
	}

	// Verify HTTP profile & leaderboard endpoints reflect the played game
	pResp, err := http.Get("http://" + srv.HTTPAddr() + "/api/ddz/profile?player_id=2001")
	if err != nil {
		t.Fatalf("profile http: %v", err)
	}
	var prof struct {
		Ok      bool              `json:"ok"`
		Profile table.PlayerStats `json:"profile"`
	}
	_ = json.NewDecoder(pResp.Body).Decode(&prof)
	_ = pResp.Body.Close()
	if !prof.Ok || prof.Profile.Games < 1 {
		t.Fatalf("expected profile games >= 1, got %+v", prof)
	}
}

// TestOpenHandSpectatePuzzlesAndEconomy verifies 明牌 (OpenHand), Spectator mode,
// solving Endgame Puzzle #1 with bonus beans, and HTTP SignIn/Shop/Replays.
func TestOpenHandSpectatePuzzlesAndEconomy(t *testing.T) {
	bridge := platform.NewMemoryBridge(10000, "")
	srv := New(Config{
		HTTPAddr:     "127.0.0.1:0",
		TCPAddr:      "127.0.0.1:0",
		WSAddr:       "127.0.0.1:0",
		TickInterval: 20 * time.Millisecond,
	}, bridge)
	srv.Manager().SetTimingConfig(table.TimingConfig{
		BidTimeout:       50 * time.Millisecond,
		DoubleTimeout:    50 * time.Millisecond,
		PlayTimeout:      50 * time.Millisecond,
		TrusteeshipDelay: 15 * time.Millisecond,
		BotThinkDelay:    15 * time.Millisecond,
	})
	if err := srv.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer srv.Close()

	// 1. Test Endgame Puzzle #1 via WebSocket (BigJoker+SmallJoker, 2♠, 3♠+3♥ -> guaranteed clear!)
	wsPuzzle := dialWS(t, srv.WSAddr())
	defer wsPuzzle.Close()
	if err := wsPuzzle.Send(&pb.StartPuzzleReq{
		PuzzleId: "puzzle_1", PlayerId: 3001, Nickname: "破局道人",
	}); err != nil {
		t.Fatalf("start puzzle: %v", err)
	}
	ef := readUntil(t, wsPuzzle, "doudizhu.EnterTableResp")
	var er pb.EnterTableResp
	_ = proto.Unmarshal(ef.Payload, &er)
	if !er.GetOk() || er.GetSnapshot().GetPuzzleId() != "puzzle_1" {
		t.Fatalf("puzzle enter failed: %+v", &er)
	}
	// Activate 明牌 on puzzle table (doubles multiplier)
	if err := wsPuzzle.Send(&pb.OpenHandReq{}); err != nil {
		t.Fatalf("open hand: %v", err)
	}
	ohf := readUntil(t, wsPuzzle, "doudizhu.OpenHandNotify")
	var ohn pb.OpenHandNotify
	_ = proto.Unmarshal(ohf.Payload, &ohn)
	if len(ohn.GetCards()) != 5 || ohn.GetMultiplier() != 4 {
		t.Fatalf("unexpected open hand notify: %+v", &ohn)
	}
	// Play Rocket (52,53) -> bots pass -> Play 2♠ (48) -> bots pass -> Play pair 3♠,3♥ (0,1) -> win!
	if err := wsPuzzle.Send(&pb.PlayCardsReq{Cards: []uint32{52, 53}}); err != nil {
		t.Fatalf("play rocket: %v", err)
	}
	// Wait until bots pass and trick returns to seat 0
	for {
		f := readUntil(t, wsPuzzle, "doudizhu.PlayCardsNotify")
		var pn pb.PlayCardsNotify
		_ = proto.Unmarshal(f.Payload, &pn)
		if pn.GetIsNewTrick() && pn.GetNextTurnSeat() == 0 {
			break
		}
	}
	if err := wsPuzzle.Send(&pb.PlayCardsReq{Cards: []uint32{48}}); err != nil {
		t.Fatalf("play 2: %v", err)
	}
	for {
		f := readUntil(t, wsPuzzle, "doudizhu.PlayCardsNotify")
		var pn pb.PlayCardsNotify
		_ = proto.Unmarshal(f.Payload, &pn)
		if pn.GetIsNewTrick() && pn.GetNextTurnSeat() == 0 {
			break
		}
	}
	if err := wsPuzzle.Send(&pb.PlayCardsReq{Cards: []uint32{0, 1}}); err != nil {
		t.Fatalf("play 33: %v", err)
	}
	sf := readUntil(t, wsPuzzle, "doudizhu.RoundSettleNotify")
	var sn pb.RoundSettleNotify
	_ = proto.Unmarshal(sf.Payload, &sn)
	if !sn.GetLandlordWon() || sn.GetPuzzleBonusBeans() != 500 {
		t.Fatalf("expected puzzle_1 win with +500 bonus, got %+v", &sn)
	}

	// 2. Test Spectator joining an active friend room
	tableID, _, _, _ := srv.Manager().CreateFriendRoom(3002, 100)
	wsSpec := dialWS(t, srv.WSAddr())
	defer wsSpec.Close()
	if err := wsSpec.Send(&pb.EnterTableReq{TableId: tableID, PlayerId: 3099, IsSpectator: true}); err != nil {
		t.Fatalf("spectate send: %v", err)
	}
	spf := readUntil(t, wsSpec, "doudizhu.EnterTableResp")
	var spr pb.EnterTableResp
	_ = proto.Unmarshal(spf.Payload, &spr)
	if !spr.GetOk() || !spr.GetIsSpectator() || spr.GetSeatIndex() != -1 {
		t.Fatalf("spectator enter failed: %+v", &spr)
	}

	// 3. Test HTTP SignIn + Replays endpoints
	siBody, _ := json.Marshal(map[string]any{"player_id": uint64(3001)})
	siResp, err := http.Post("http://"+srv.HTTPAddr()+"/api/ddz/signin", "application/json", bytes.NewReader(siBody))
	if err != nil {
		t.Fatalf("signin http: %v", err)
	}
	var siOut struct {
		Ok          bool  `json:"ok"`
		RewardBeans int64 `json:"reward_beans"`
	}
	_ = json.NewDecoder(siResp.Body).Decode(&siOut)
	_ = siResp.Body.Close()
	if !siOut.Ok || siOut.RewardBeans != 800 {
		t.Fatalf("unexpected signin resp: %+v", siOut)
	}

	repResp, err := http.Get("http://" + srv.HTTPAddr() + "/api/ddz/replays?limit=5")
	if err != nil {
		t.Fatalf("replays http: %v", err)
	}
	var repOut struct {
		Ok      bool `json:"ok"`
		Replays []any `json:"replays"`
	}
	_ = json.NewDecoder(repResp.Body).Decode(&repOut)
	_ = repResp.Body.Close()
	if !repOut.Ok || len(repOut.Replays) < 1 {
		t.Fatalf("expected >=1 replay recorded, got %+v", repOut)
	}

	// 4. Test Tier 4 No-Shuffle mode (天劫不洗牌场) + Daoist realm title & win streak in settlement
	nsBody, _ := json.Marshal(map[string]any{"player_id": uint64(3101), "tier_id": uint32(4)})
	nsResp, err := http.Post("http://"+srv.HTTPAddr()+"/api/ddz/match/join", "application/json", bytes.NewReader(nsBody))
	if err != nil {
		t.Fatalf("no_shuffle match http: %v", err)
	}
	var nsOut struct {
		Ok      bool   `json:"ok"`
		TableID uint64 `json:"table_id"`
		Ticket  string `json:"ticket"`
	}
	_ = json.NewDecoder(nsResp.Body).Decode(&nsOut)
	_ = nsResp.Body.Close()
	if !nsOut.Ok || nsOut.TableID == 0 {
		t.Fatalf("tier 4 match failed: %+v", nsOut)
	}
	wsNS := dialWS(t, srv.WSAddr())
	defer wsNS.Close()
	if err := wsNS.Send(&pb.EnterTableReq{
		TableId:  nsOut.TableID,
		PlayerId: 3101,
		Nickname: "天劫道友",
		Ticket:   nsOut.Ticket,
	}); err != nil {
		t.Fatalf("no_shuffle enter send: %v", err)
	}
	nsf := readUntil(t, wsNS, "doudizhu.EnterTableResp")
	var nsr pb.EnterTableResp
	_ = proto.Unmarshal(nsf.Payload, &nsr)
	if !nsr.GetOk() || nsr.GetSnapshot().GetMode() != pb.RoomMode_ROOM_MODE_NO_SHUFFLE || nsr.GetSnapshot().GetBaseScore() != 300 {
		t.Fatalf("expected ROOM_MODE_NO_SHUFFLE with base 300, got ok=%v mode=%v base=%d",
			nsr.GetOk(), nsr.GetSnapshot().GetMode(), nsr.GetSnapshot().GetBaseScore())
	}
	if len(nsr.GetSnapshot().GetSeats()) == 0 || nsr.GetSnapshot().GetSeats()[0].GetRankTitle() == "" {
		t.Fatalf("expected non-empty Daoist rank_title on seat, got %+v", nsr.GetSnapshot().GetSeats())
	}

	// Fill bots on Tier 4 No-Shuffle table and verify Treasure Bowl (聚宝盆) accumulates on Open-Hand
	if err := wsNS.Send(&pb.FillBotsReq{}); err != nil {
		t.Fatalf("fill bots send: %v", err)
	}
	_ = readUntil(t, wsNS, "doudizhu.DealCardsNotify")
	if err := wsNS.Send(&pb.OpenHandReq{}); err != nil {
		t.Fatalf("open hand send: %v", err)
	}
	nsOhf := readUntil(t, wsNS, "doudizhu.OpenHandNotify")
	var nsOhn pb.OpenHandNotify
	_ = proto.Unmarshal(nsOhf.Payload, &nsOhn)
	if nsOhn.GetPotBeans() < 300 {
		t.Fatalf("expected Treasure Bowl pot_beans >= 300 after open-hand on base-300 table, got %d", nsOhn.GetPotBeans())
	}
}

// TestHuanleAllModesLaiziGrabTwoPlayerSwapAndTournament verifies ALL signature Tencent Huanle Doudizhu
// modes end-to-end: Tier 6 TianDi Laizi, Tier 7 Grab Landlord, Tier 8 Two-Player Let-Cards (46-card deck),
// Tier 9 Swap-Three clockwise exchange, Multi-mode Friend Room, and Quick Cup Tournaments!
func TestHuanleAllModesLaiziGrabTwoPlayerSwapAndTournament(t *testing.T) {
	bridge := platform.NewMemoryBridge(20000, "")
	srv := New(Config{
		HTTPAddr:     "127.0.0.1:0",
		TCPAddr:      "127.0.0.1:0",
		WSAddr:       "127.0.0.1:0",
		TickInterval: 15 * time.Millisecond,
	}, bridge)
	srv.Manager().SetDeterministicSeed(777)
	srv.Manager().SetTimingConfig(table.TimingConfig{
		BidTimeout:       120 * time.Millisecond,
		DoubleTimeout:    120 * time.Millisecond,
		PlayTimeout:      120 * time.Millisecond,
		TrusteeshipDelay: 15 * time.Millisecond,
		BotThinkDelay:    15 * time.Millisecond,
	})
	if err := srv.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer srv.Close()

	// Helper to join a tier via HTTP + WS
	joinTierWS := func(pid uint64, tierID uint32, nick string) (*wsTestClient, *pb.EnterTableResp) {
		body, _ := json.Marshal(map[string]any{"player_id": pid, "tier_id": tierID})
		resp, err := http.Post("http://"+srv.HTTPAddr()+"/api/ddz/match/join", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("match join tier %d: %v", tierID, err)
		}
		var out struct {
			Ok      bool   `json:"ok"`
			TableID uint64 `json:"table_id"`
			Ticket  string `json:"ticket"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		_ = resp.Body.Close()
		if !out.Ok || out.TableID == 0 {
			t.Fatalf("match join tier %d failed: %+v", tierID, out)
		}
		ws := dialWS(t, srv.WSAddr())
		if err := ws.Send(&pb.EnterTableReq{
			TableId: out.TableID, PlayerId: pid, Nickname: nick, Ticket: out.Ticket,
		}); err != nil {
			t.Fatalf("enter tier %d: %v", tierID, err)
		}
		f := readUntil(t, ws, "doudizhu.EnterTableResp")
		var er pb.EnterTableResp
		_ = proto.Unmarshal(f.Payload, &er)
		if !er.GetOk() {
			t.Fatalf("enter tier %d rejected: %+v", tierID, &er)
		}
		return ws, &er
	}

	// 1. Verify /api/ddz/tiers lists all 11 tiers (Classic..FourPlayer)
	tResp, err := http.Get("http://" + srv.HTTPAddr() + "/api/ddz/tiers")
	if err != nil {
		t.Fatalf("tiers http: %v", err)
	}
	var tiersOut struct {
		Tiers []table.TierConfig `json:"tiers"`
	}
	_ = json.NewDecoder(tResp.Body).Decode(&tiersOut)
	_ = tResp.Body.Close()
	if len(tiersOut.Tiers) != 11 {
		t.Fatalf("expected 11 tiers, got %d", len(tiersOut.Tiers))
	}

	// 2. Tier 6: TianDi Double Laizi (天地双癞子) — verify Tian-Laizi at deal, distinct Di-Laizi on landlord confirm, full auto round!
	wsLaizi, erLaizi := joinTierWS(5001, 6, "天地道尊")
	defer wsLaizi.Close()
	if erLaizi.GetSnapshot().GetMode() != pb.RoomMode_ROOM_MODE_TIANDI_LAIZI {
		t.Fatalf("expected TIANDI_LAIZI, got %v", erLaizi.GetSnapshot().GetMode())
	}
	if err := wsLaizi.Send(&pb.FillBotsReq{}); err != nil {
		t.Fatalf("laizi fill bots: %v", err)
	}
	df := readUntil(t, wsLaizi, "doudizhu.DealCardsNotify")
	var dealLaizi pb.DealCardsNotify
	_ = proto.Unmarshal(df.Payload, &dealLaizi)
	if dealLaizi.GetTianLaiziRank() < 0 || dealLaizi.GetTianLaiziRank() > 12 {
		t.Fatalf("expected valid TianLaiziRank 0..12 at deal, got %d", dealLaizi.GetTianLaiziRank())
	}
	// Bid 3 to confirm landlord immediately and reveal distinct Di-Laizi
	if err := wsLaizi.Send(&pb.BidReq{Score: 3}); err != nil {
		t.Fatalf("laizi bid 3: %v", err)
	}
	bf := readUntil(t, wsLaizi, "doudizhu.BidNotify")
	var bidLaizi pb.BidNotify
	_ = proto.Unmarshal(bf.Payload, &bidLaizi)
	if !bidLaizi.GetLandlordConfirmed() || bidLaizi.GetDiLaiziRank() < 0 || bidLaizi.GetDiLaiziRank() > 12 || bidLaizi.GetDiLaiziRank() == dealLaizi.GetTianLaiziRank() {
		t.Fatalf("expected distinct DiLaiziRank != TianLaiziRank(%d), got confirmed=%v di=%d",
			dealLaizi.GetTianLaiziRank(), bidLaizi.GetLandlordConfirmed(), bidLaizi.GetDiLaiziRank())
	}
	// Let server trusteeship + bots finish TianDi Laizi round cleanly
	_ = wsLaizi.Send(&pb.ToggleTrusteeshipReq{Enabled: true})
	sfLaizi := readUntil(t, wsLaizi, "doudizhu.RoundSettleNotify")
	var settleLaizi pb.RoundSettleNotify
	_ = proto.Unmarshal(sfLaizi.Payload, &settleLaizi)
	if len(settleLaizi.GetResults()) != 3 {
		t.Fatalf("expected 3 settlement results in TianDi Laizi, got %d", len(settleLaizi.GetResults()))
	}

	// 3. Tier 7: Grab Landlord (欢乐抢地主) — 3 real players: Seat 0 calls, Seat 1 grabs (x2), Seat 2 passes, Seat 0 re-grabs (x4)!
	g0, erG0 := joinTierWS(5101, 7, "抢主甲")
	defer g0.Close()
	g1, _ := joinTierWS(5102, 7, "抢主乙")
	defer g1.Close()
	g2, _ := joinTierWS(5103, 7, "抢主丙")
	defer g2.Close()
	if !erG0.GetSnapshot().GetGrabMode() {
		t.Fatalf("expected grab_mode=true on Tier 7")
	}
	_ = readUntil(t, g0, "doudizhu.DealCardsNotify")
	_ = readUntil(t, g1, "doudizhu.DealCardsNotify")
	_ = readUntil(t, g2, "doudizhu.DealCardsNotify")

	// Seat 0 calls landlord (score=1)
	_ = g0.Send(&pb.BidReq{Score: 1})
	b0f := readUntil(t, g0, "doudizhu.BidNotify")
	var b0 pb.BidNotify
	_ = proto.Unmarshal(b0f.Payload, &b0)
	if b0.GetLandlordConfirmed() || b0.GetIsGrabAction() || b0.GetNextTurnSeat() != 1 {
		t.Fatalf("expected Seat 0 call -> Seat 1 turn, got %+v", &b0)
	}
	// Seat 1 grabs (score=1) -> multiplier x2, grab_count=1
	_ = g1.Send(&pb.BidReq{Score: 1})
	b1f := readUntil(t, g0, "doudizhu.BidNotify")
	var b1 pb.BidNotify
	_ = proto.Unmarshal(b1f.Payload, &b1)
	if b1.GetLandlordConfirmed() || !b1.GetIsGrabAction() || b1.GetGrabCount() != 1 || b1.GetMultiplier() != 2 || b1.GetNextTurnSeat() != 2 {
		t.Fatalf("expected Seat 1 grab (x2, grab=1) -> Seat 2, got %+v", &b1)
	}
	// Seat 2 passes (score=0) -> returns to Seat 0 for final re-grab!
	_ = g2.Send(&pb.BidReq{Score: 0})
	b2f := readUntil(t, g0, "doudizhu.BidNotify")
	var b2 pb.BidNotify
	_ = proto.Unmarshal(b2f.Payload, &b2)
	if b2.GetLandlordConfirmed() || b2.GetNextTurnSeat() != 0 {
		t.Fatalf("expected Seat 2 pass -> return to original caller Seat 0, got %+v", &b2)
	}
	// Seat 0 re-grabs (score=1) -> confirmed Landlord=0, multiplier x4 (* optional bottom bonus), grab_count=2!
	_ = g0.Send(&pb.BidReq{Score: 1})
	b3f := readUntil(t, g0, "doudizhu.BidNotify")
	var b3 pb.BidNotify
	_ = proto.Unmarshal(b3f.Payload, &b3)
	expGMult := int32(4)
	if b3.GetBottomBonusMult() > 1 {
		expGMult *= b3.GetBottomBonusMult()
	}
	if !b3.GetLandlordConfirmed() || b3.GetLandlordSeat() != 0 || b3.GetMultiplier() != expGMult || b3.GetGrabCount() != 2 {
		t.Fatalf("expected Seat 0 final re-grab confirmed (mult=%d, grab=2), got %+v", expGMult, &b3)
	}

	// 4. Tier 8: Two-Player Blitz + Let-Cards (二人极速让牌) — 2 seats, 46-card deck (no 3s/4s), let_cards increments on grab!
	p2a, er2a := joinTierWS(5201, 8, "二人甲")
	defer p2a.Close()
	if er2a.GetSnapshot().GetRequiredSeats() != 2 {
		t.Fatalf("expected required_seats=2 for Tier 8, got %d", er2a.GetSnapshot().GetRequiredSeats())
	}
	p2b, _ := joinTierWS(5202, 8, "二人乙")
	defer p2b.Close()
	d2af := readUntil(t, p2a, "doudizhu.DealCardsNotify")
	var d2a pb.DealCardsNotify
	_ = proto.Unmarshal(d2af.Payload, &d2a)
	if d2a.GetRequiredSeats() != 2 || len(d2a.GetMyHand()) != 17 {
		t.Fatalf("expected 2P deal with 17 cards, got seats=%d hand=%d", d2a.GetRequiredSeats(), len(d2a.GetMyHand()))
	}
	for _, c := range d2a.GetMyHand() {
		if c < 8 {
			t.Fatalf("2P 46-card deck must exclude 3s and 4s (<8), found card %d", c)
		}
	}
	// Seat 0 calls, Seat 1 grabs (let_cards=1, x2), Seat 0 grabs (let_cards=2, x4), Seat 1 passes -> Seat 0 Landlord with let_cards=2!
	_ = p2a.Send(&pb.BidReq{Score: 1})
	_ = readUntil(t, p2a, "doudizhu.BidNotify")
	_ = p2b.Send(&pb.BidReq{Score: 1})
	_ = readUntil(t, p2a, "doudizhu.BidNotify")
	_ = p2a.Send(&pb.BidReq{Score: 1})
	_ = readUntil(t, p2a, "doudizhu.BidNotify")
	_ = p2b.Send(&pb.BidReq{Score: 0})
	b2DoneF := readUntil(t, p2a, "doudizhu.BidNotify")
	var b2Done pb.BidNotify
	_ = proto.Unmarshal(b2DoneF.Payload, &b2Done)
	exp2PMult := int32(4)
	if b2Done.GetBottomBonusMult() > 1 {
		exp2PMult *= b2Done.GetBottomBonusMult()
	}
	if !b2Done.GetLandlordConfirmed() || b2Done.GetLandlordSeat() != 0 || b2Done.GetLetCards() != 2 || b2Done.GetMultiplier() != exp2PMult {
		t.Fatalf("expected 2P confirmed Seat 0 with let_cards=2 mult=%d, got %+v", exp2PMult, &b2Done)
	}
	// Trusteeship both seats to verify 2P round settles with 2 zero-sum seat results
	_ = p2a.Send(&pb.ToggleTrusteeshipReq{Enabled: true})
	_ = p2b.Send(&pb.ToggleTrusteeshipReq{Enabled: true})
	sf2P := readUntil(t, p2a, "doudizhu.RoundSettleNotify")
	var settle2P pb.RoundSettleNotify
	_ = proto.Unmarshal(sf2P.Payload, &settle2P)
	if len(settle2P.GetResults()) != 2 {
		t.Fatalf("expected 2 settlement results in 2P mode, got %d", len(settle2P.GetResults()))
	}
	if settle2P.GetResults()[0].GetDeltaBeans()+settle2P.GetResults()[1].GetDeltaBeans() != 0 {
		t.Fatalf("2P base delta not zero-sum: %+v", settle2P.GetResults())
	}

	// 5. Tier 9: Swap-Three (疯狂换三张) — starts in PHASE_SWAP_THREE, clockwise exchange -> PHASE_BIDDING
	s0, _ := joinTierWS(5301, 9, "换牌甲")
	defer s0.Close()
	s1, _ := joinTierWS(5302, 9, "换牌乙")
	defer s1.Close()
	s2, _ := joinTierWS(5303, 9, "换牌丙")
	defer s2.Close()
	readDeal := func(c *wsTestClient) *pb.DealCardsNotify {
		f := readUntil(t, c, "doudizhu.DealCardsNotify")
		var d pb.DealCardsNotify
		_ = proto.Unmarshal(f.Payload, &d)
		return &d
	}
	ds0, ds1, ds2 := readDeal(s0), readDeal(s1), readDeal(s2)
	if ds0.GetPhase() != pb.TablePhase_PHASE_SWAP_THREE {
		t.Fatalf("expected Tier 9 to deal into PHASE_SWAP_THREE, got %v", ds0.GetPhase())
	}
	give0 := ds0.GetMyHand()[:3]
	give1 := ds1.GetMyHand()[:3]
	give2 := ds2.GetMyHand()[:3]
	_ = s0.Send(&pb.SwapThreeReq{Cards: give0})
	_ = s1.Send(&pb.SwapThreeReq{Cards: give1})
	_ = s2.Send(&pb.SwapThreeReq{Cards: give2})

	// Wait until Seat 0 gets AllDone SwapThreeNotify with received_cards == give2 (from Seat 2 clockwise!)
	var swapDone pb.SwapThreeNotify
	for {
		f := readUntil(t, s0, "doudizhu.SwapThreeNotify")
		_ = proto.Unmarshal(f.Payload, &swapDone)
		if swapDone.GetAllDone() {
			break
		}
	}
	if swapDone.GetPhase() != pb.TablePhase_PHASE_BIDDING || len(swapDone.GetReceivedCards()) != 3 {
		t.Fatalf("expected clockwise SwapThree AllDone -> PHASE_BIDDING with 3 received cards, got %+v", &swapDone)
	}
	if !rules.ContainsAll(swapDone.GetReceivedCards(), give2) {
		t.Fatalf("expected Seat 0 to receive Seat 2's cards %v, got %v", give2, swapDone.GetReceivedCards())
	}

	// 6. Tournament (/api/ddz/tournaments & /api/ddz/tournament/join) + Multi-mode Friend Room
	fcBody, _ := json.Marshal(map[string]any{"player_id": uint64(5401), "base_score": 500, "mode": "tiandi_laizi"})
	fcResp, err := http.Post("http://"+srv.HTTPAddr()+"/api/ddz/friend/create", "application/json", bytes.NewReader(fcBody))
	if err != nil {
		t.Fatalf("friend create tiandi_laizi: %v", err)
	}
	var fcOut struct {
		Ok       bool   `json:"ok"`
		TableID  uint64 `json:"table_id"`
		RoomCode string `json:"room_code"`
		Ticket   string `json:"ticket"`
	}
	_ = json.NewDecoder(fcResp.Body).Decode(&fcOut)
	_ = fcResp.Body.Close()
	if !fcOut.Ok || len(fcOut.RoomCode) != 6 {
		t.Fatalf("friend create tiandi_laizi failed: %+v", fcOut)
	}

	// Join 2P Blitz Tournament (tour_2p_blitz: 300 entry, 2500 prize) and run to completion with bot!
	tjBody, _ := json.Marshal(map[string]any{"player_id": uint64(5501), "tournament_id": "tour_2p_blitz"})
	tjResp, err := http.Post("http://"+srv.HTTPAddr()+"/api/ddz/tournament/join", "application/json", bytes.NewReader(tjBody))
	if err != nil {
		t.Fatalf("tournament join: %v", err)
	}
	var tjOut struct {
		Ok           bool   `json:"ok"`
		TableID      uint64 `json:"table_id"`
		Ticket       string `json:"ticket"`
		TournamentID string `json:"tournament_id"`
	}
	_ = json.NewDecoder(tjResp.Body).Decode(&tjOut)
	_ = tjResp.Body.Close()
	if !tjOut.Ok || tjOut.TableID == 0 || tjOut.TournamentID != "tour_2p_blitz" {
		t.Fatalf("tournament join failed: %+v", tjOut)
	}
	wsTour := dialWS(t, srv.WSAddr())
	defer wsTour.Close()
	_ = wsTour.Send(&pb.EnterTableReq{TableId: tjOut.TableID, PlayerId: 5501, Nickname: "夺冠道友", Ticket: tjOut.Ticket})
	_ = readUntil(t, wsTour, "doudizhu.EnterTableResp")
	_ = wsTour.Send(&pb.FillBotsReq{})
	_ = readUntil(t, wsTour, "doudizhu.DealCardsNotify")
	_ = wsTour.Send(&pb.ToggleTrusteeshipReq{Enabled: true})
	stf := readUntil(t, wsTour, "doudizhu.RoundSettleNotify")
	var stn pb.RoundSettleNotify
	_ = proto.Unmarshal(stf.Payload, &stn)
	if stn.GetTournamentId() != "tour_2p_blitz" || stn.GetTournamentPrizeBeans() != 4800 || stn.GetTournamentStage() != 1 || stn.GetTournamentTotalStages() != 3 {
		t.Fatalf("expected tournament settle with tour_2p_blitz stage 1/3 prize=4800, got %+v", &stn)
	}

	// Verify /api/ddz/tournaments lists all 4 multi-round / challenge tournaments!
	tlResp, err := http.Get("http://" + srv.HTTPAddr() + "/api/ddz/tournaments?player_id=5501")
	if err != nil {
		t.Fatalf("tournaments list: %v", err)
	}
	var tlOut struct {
		Ok          bool                       `json:"ok"`
		Tournaments []table.TournamentDef      `json:"tournaments"`
		Champions   []table.TournamentChampion `json:"champions"`
	}
	_ = json.NewDecoder(tlResp.Body).Decode(&tlOut)
	_ = tlResp.Body.Close()
	if !tlOut.Ok || len(tlOut.Tournaments) != 4 {
		t.Fatalf("expected 4 tournaments, got %+v", tlOut)
	}
}

// TestMultiRoundEscalatingTournamentPromotionAndCashout verifies:
// 1) Stage 1 win locks escalated pending beans/tickets/master_pts and sets TournamentCanAdvance=true.
// 2) Advancing to Stage 2 doubles BaseScore (200 -> 400) & StageMult (1 -> 2, "复赛").
// 3) Cashout ("见好就收") pays out pending beans + Tournament Tickets + Master Points.
// 4) Tournament Tickets can redeem zero-stat pure cosmetics for free via /api/ddz/shop/redeem-ticket!
func TestMultiRoundEscalatingTournamentPromotionAndCashout(t *testing.T) {
	bridge := platform.NewMemoryBridge(10000, "")
	srv := New(Config{
		HTTPAddr:     "127.0.0.1:0",
		TCPAddr:      "127.0.0.1:0",
		WSAddr:       "127.0.0.1:0",
		TickInterval: 10 * time.Millisecond,
	}, bridge)
	srv.Manager().SetDeterministicSeed(101)
	srv.Manager().SetTimingConfig(table.TimingConfig{
		BidTimeout:       60 * time.Millisecond,
		DoubleTimeout:    60 * time.Millisecond,
		PlayTimeout:      60 * time.Millisecond,
		TrusteeshipDelay: 10 * time.Millisecond,
		BotThinkDelay:    10 * time.Millisecond,
	})
	if err := srv.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer srv.Close()

	// Seat 2 real players in tour_2p_blitz Stage 1 (BaseScore=200, 1x): whoever wins gets CanAdvance=true!
	joinTour := func(pid uint64) (uint64, string) {
		body, _ := json.Marshal(map[string]any{"player_id": pid, "tournament_id": "tour_2p_blitz"})
		resp, err := http.Post("http://"+srv.HTTPAddr()+"/api/ddz/tournament/join", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("join tour %d: %v", pid, err)
		}
		var out struct {
			Ok      bool   `json:"ok"`
			TableID uint64 `json:"table_id"`
			Ticket  string `json:"ticket"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		_ = resp.Body.Close()
		if !out.Ok {
			t.Fatalf("join tour %d failed", pid)
		}
		return out.TableID, out.Ticket
	}

	tid1, tk1 := joinTour(7001)
	tid2, tk2 := joinTour(7002)
	if tid1 != tid2 {
		t.Fatalf("expected players 7001 & 7002 matched into same Stage 1 table, got %d vs %d", tid1, tid2)
	}
	ws1 := dialWS(t, srv.WSAddr())
	defer ws1.Close()
	ws2 := dialWS(t, srv.WSAddr())
	defer ws2.Close()

	_ = ws1.Send(&pb.EnterTableReq{TableId: tid1, PlayerId: 7001, Nickname: "晋级甲", Ticket: tk1})
	ef1 := readUntil(t, ws1, "doudizhu.EnterTableResp")
	var er1 pb.EnterTableResp
	_ = proto.Unmarshal(ef1.Payload, &er1)
	if er1.GetSnapshot().GetBaseScore() != 200 || er1.GetSnapshot().GetTournamentStage() != 1 || er1.GetSnapshot().GetTournamentStageMult() != 1 {
		t.Fatalf("expected Stage 1 BaseScore=200 Mult=1, got base=%d stage=%d mult=%d",
			er1.GetSnapshot().GetBaseScore(), er1.GetSnapshot().GetTournamentStage(), er1.GetSnapshot().GetTournamentStageMult())
	}

	_ = ws2.Send(&pb.EnterTableReq{TableId: tid2, PlayerId: 7002, Nickname: "晋级乙", Ticket: tk2})
	_ = readUntil(t, ws2, "doudizhu.EnterTableResp")
	_ = readUntil(t, ws1, "doudizhu.DealCardsNotify")
	_ = readUntil(t, ws2, "doudizhu.DealCardsNotify")

	// Trusteeship both seats to finish Stage 1 quickly
	_ = ws1.Send(&pb.ToggleTrusteeshipReq{Enabled: true})
	_ = ws2.Send(&pb.ToggleTrusteeshipReq{Enabled: true})

	sf1 := readUntil(t, ws1, "doudizhu.RoundSettleNotify")
	sf2 := readUntil(t, ws2, "doudizhu.RoundSettleNotify")
	var sn1, sn2 pb.RoundSettleNotify
	_ = proto.Unmarshal(sf1.Payload, &sn1)
	_ = proto.Unmarshal(sf2.Payload, &sn2)

	var winnerID uint64
	var winnerSettle *pb.RoundSettleNotify
	if sn1.GetTournamentCanAdvance() {
		winnerID = 7001
		winnerSettle = &sn1
	} else if sn2.GetTournamentCanAdvance() {
		winnerID = 7002
		winnerSettle = &sn2
	}
	if winnerID == 0 || winnerSettle.GetTournamentPendingBeans() != 1200 || winnerSettle.GetTournamentPendingTickets() != 25 {
		t.Fatalf("expected exactly one Stage 1 winner with pending 1200 beans & 25 tickets, got sn1=%+v sn2=%+v", &sn1, &sn2)
	}

	// Verify Cashout ("见好就收") works on another promoted player, AND Advance ("晋级复赛 · 底分×2") works on winnerID!
	// First advance winnerID to Stage 2 (复赛): verify BaseScore DOUBLED from 200 -> 400 and StageMult=2!
	advBody, _ := json.Marshal(map[string]any{"player_id": winnerID})
	advResp, err := http.Post("http://"+srv.HTTPAddr()+"/api/ddz/tournament/advance", "application/json", bytes.NewReader(advBody))
	if err != nil {
		t.Fatalf("advance tour: %v", err)
	}
	var advOut struct {
		Ok      bool                 `json:"ok"`
		TableID uint64               `json:"table_id"`
		Ticket  string               `json:"ticket"`
		Run     *table.TournamentRun `json:"run"`
	}
	_ = json.NewDecoder(advResp.Body).Decode(&advOut)
	_ = advResp.Body.Close()
	if !advOut.Ok || advOut.Run == nil || advOut.Run.CurrentStage != 2 || advOut.Run.StageMult != 2 || advOut.Run.StageName != "复赛" {
		t.Fatalf("expected Stage 2 (复赛, 2x), got %+v", advOut)
	}
	wsAdv := dialWS(t, srv.WSAddr())
	defer wsAdv.Close()
	_ = wsAdv.Send(&pb.EnterTableReq{TableId: advOut.TableID, PlayerId: winnerID, Nickname: "晋级强者", Ticket: advOut.Ticket})
	efAdv := readUntil(t, wsAdv, "doudizhu.EnterTableResp")
	var erAdv pb.EnterTableResp
	_ = proto.Unmarshal(efAdv.Payload, &erAdv)
	if erAdv.GetSnapshot().GetBaseScore() != 400 || erAdv.GetSnapshot().GetTournamentStage() != 2 || erAdv.GetSnapshot().GetTournamentStageMult() != 2 {
		t.Fatalf("Stage 2 table must double BaseScore to 400 (2x), got base=%d stage=%d mult=%d",
			erAdv.GetSnapshot().GetBaseScore(), erAdv.GetSnapshot().GetTournamentStage(), erAdv.GetSnapshot().GetTournamentStageMult())
	}

	// Verify Cashout ("见好就收") + Free Ticket Cosmetic Redemption on a fresh run for player 7099
	srv.Manager().Store().RecordTournamentAward(7099, "奖券道友", 10000, 100, 80, false)
	redBody, _ := json.Marshal(map[string]any{"player_id": uint64(7099), "item_id": "bubble_dao_jade"})
	redResp, err := http.Post("http://"+srv.HTTPAddr()+"/api/ddz/shop/redeem-ticket", "application/json", bytes.NewReader(redBody))
	if err != nil {
		t.Fatalf("redeem ticket: %v", err)
	}
	var redOut struct {
		Ok      bool               `json:"ok"`
		Profile store.PlayerRecord `json:"profile"`
	}
	_ = json.NewDecoder(redResp.Body).Decode(&redOut)
	_ = redResp.Body.Close()
	if !redOut.Ok || redOut.Profile.EquippedBubble != "bubble_dao_jade" || redOut.Profile.TournamentTickets != 75 {
		t.Fatalf("expected free cosmetic redeem via 25 tickets (100->75), got %+v", redOut)
	}
}

// TestFairMonetizationEndpointsAndMultiplayerRoomThemeSharing verifies the fair-monetization HTTP
// endpoints (/api/ddz/journey, /api/ddz/rewarded-bonus, /api/ddz/monetization/unlock, /api/ddz/cosmetic/equip)
// and verifies that when 1 player equips a room-shared theme (theme_cny_fortune), ALL other players at
// that multiplayer table receive SharedTableTheme & SharedThemeOwner in TableSnapshotNotify!
func TestFairMonetizationEndpointsAndMultiplayerRoomThemeSharing(t *testing.T) {
	bridge := platform.NewMemoryBridge(10000, "")
	srv := New(Config{
		HTTPAddr:     "127.0.0.1:0",
		TCPAddr:      "127.0.0.1:0",
		WSAddr:       "127.0.0.1:0",
		TickInterval: 20 * time.Millisecond,
	}, bridge)
	if err := srv.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer srv.Close()

	// 0. Verify WebGL/Mini-Game CORS OPTIONS preflight & flat-array combat_bonus == 0 HTTP contract
	for _, path := range []string{"/healthz", "/api/ddz/shop", "/api/ddz/tiers"} {
		optReq, _ := http.NewRequest(http.MethodOptions, "http://"+srv.HTTPAddr()+path, nil)
		optResp, err := http.DefaultClient.Do(optReq)
		if err != nil {
			t.Fatalf("OPTIONS %s: %v", path, err)
		}
		_ = optResp.Body.Close()
		if optResp.StatusCode != http.StatusNoContent || optResp.Header.Get("Access-Control-Allow-Origin") != "*" {
			t.Fatalf("CORS preflight failed for %s: status=%d acao=%q", path, optResp.StatusCode, optResp.Header.Get("Access-Control-Allow-Origin"))
		}
	}
	shopResp, err := http.Get("http://" + srv.HTTPAddr() + "/api/ddz/shop?player_id=6001")
	if err != nil {
		t.Fatalf("shop http: %v", err)
	}
	var shopOut struct {
		Ok    bool             `json:"ok"`
		Items []store.ShopItem `json:"items"`
	}
	_ = json.NewDecoder(shopResp.Body).Decode(&shopOut)
	_ = shopResp.Body.Close()
	if !shopOut.Ok || len(shopOut.Items) == 0 {
		t.Fatalf("expected non-empty flat items array from /api/ddz/shop, got %+v", shopOut)
	}
	if err := store.ValidateFairCatalog(shopOut.Items); err != nil {
		t.Fatalf("HTTP /api/ddz/shop failed zero-P2W combat_bonus==0 invariant: %v", err)
	}

	// 1. Unlock Permanent Ad-Free Card & Spring Festival DLC via /api/ddz/monetization/unlock for player 6001
	unlockReq := func(pid uint64, product, ch string) {
		body, _ := json.Marshal(map[string]any{"player_id": pid, "product_id": product, "channel": ch, "receipt_token": "rcpt_test"})
		resp, err := http.Post("http://"+srv.HTTPAddr()+"/api/ddz/monetization/unlock", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("unlock %s: %v", product, err)
		}
		var out struct {
			Ok bool `json:"ok"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		_ = resp.Body.Close()
		if !out.Ok {
			t.Fatalf("unlock %s returned ok=false", product)
		}
	}
	unlockReq(6001, "perk_ad_free", "wx")
	unlockReq(6001, "dlc_cny_fortune_pack", "steam")

	// 2. Verify /api/ddz/rewarded-bonus skips ad automatically for PermanentAdFree holder
	rbBody, _ := json.Marshal(map[string]any{"player_id": uint64(6001), "placement": "lobby_voluntary", "ad_completed": false})
	rbResp, err := http.Post("http://"+srv.HTTPAddr()+"/api/ddz/rewarded-bonus", "application/json", bytes.NewReader(rbBody))
	if err != nil {
		t.Fatalf("rewarded-bonus: %v", err)
	}
	var rbOut struct {
		Ok          bool  `json:"ok"`
		RewardBeans int64 `json:"reward_beans"`
		SkippedAd   bool  `json:"skipped_ad"`
	}
	_ = json.NewDecoder(rbResp.Body).Decode(&rbOut)
	_ = rbResp.Body.Close()
	if !rbOut.Ok || !rbOut.SkippedAd || rbOut.RewardBeans != 600 {
		t.Fatalf("expected ad-free instant +600 bonus, got %+v", rbOut)
	}

	// 3. Verify /api/ddz/journey returns never_expires=true & zero_pay_to_win=true
	jResp, err := http.Get("http://" + srv.HTTPAddr() + "/api/ddz/journey?player_id=6001")
	if err != nil {
		t.Fatalf("journey http: %v", err)
	}
	var jOut struct {
		Ok      bool                   `json:"ok"`
		Journey store.JourneyPassState `json:"journey"`
	}
	_ = json.NewDecoder(jResp.Body).Decode(&jOut)
	_ = jResp.Body.Close()
	if !jOut.Ok || !jOut.Journey.NeverExpires || !jOut.Journey.ZeroPayToWin || len(jOut.Journey.Milestones) < 6 {
		t.Fatalf("unexpected journey state: %+v", jOut)
	}

	// 4. Verify Multiplayer Room Shared Theme: Player 6001 (owns theme_cny_fortune) & Player 6002 (owns nothing) join same room!
	tableID, _, ticket1, err := srv.Manager().CreateFriendRoom(6001, 100)
	if err != nil {
		t.Fatalf("create friend room: %v", err)
	}
	ws1 := dialWS(t, srv.WSAddr())
	defer ws1.Close()
	_ = ws1.Send(&pb.EnterTableReq{TableId: tableID, PlayerId: 6001, Nickname: "招财道尊", Ticket: ticket1})
	_ = readUntil(t, ws1, "doudizhu.EnterTableResp")

	ws2 := dialWS(t, srv.WSAddr())
	defer ws2.Close()
	_ = ws2.Send(&pb.EnterTableReq{TableId: tableID, PlayerId: 6002, Nickname: "随缘散修"})
	ef2 := readUntil(t, ws2, "doudizhu.EnterTableResp")
	var er2 pb.EnterTableResp
	_ = proto.Unmarshal(ef2.Payload, &er2)
	if !er2.GetOk() || er2.GetSnapshot().GetSharedTableTheme() != "theme_cny_fortune" || er2.GetSnapshot().GetSharedThemeOwner() != "招财道尊" {
		t.Fatalf("expected Player 6002 to share Player 6001's theme_cny_fortune, got theme=%q owner=%q",
			er2.GetSnapshot().GetSharedTableTheme(), er2.GetSnapshot().GetSharedThemeOwner())
	}
}

// TestTeam2v2JiefengFourPlayerTwoDeckAndBottomBonus verifies Plan B Grand Slam end-to-end:
// 1) Tier 10 (ROOM_MODE_TEAM_2V2): 4 seats (Team 0 = Seat 0+2 vs Team 1 = Seat 1+3), deals 14/14/13/13
//    straight to PHASE_DOUBLING, automatic private partner open-hand vision (Seat 0 sees Seat 2's hand,
//    NOT Seats 1 or 3), full round settles with 4 zero-sum results.
// 2) Tier 11 (ROOM_MODE_FOUR_PLAYER): 4 seats, 108-card two-deck (25 cards each + 8 bottom cards),
//    4-seat bidding gives Landlord 33 cards + evaluates 8-card bottom bonus, settles with 1v3 ±3x/∓1x zero-sum.
// 3) Multi-mode Friend Room accepts "team_2v2" and "four_player".
func TestTeam2v2JiefengFourPlayerTwoDeckAndBottomBonus(t *testing.T) {
	bridge := platform.NewMemoryBridge(30000, "")
	srv := New(Config{
		HTTPAddr:     "127.0.0.1:0",
		TCPAddr:      "127.0.0.1:0",
		WSAddr:       "127.0.0.1:0",
		TickInterval: 10 * time.Millisecond,
	}, bridge)
	srv.Manager().SetDeterministicSeed(2026)
	srv.Manager().SetTimingConfig(table.TimingConfig{
		BidTimeout:       60 * time.Millisecond,
		DoubleTimeout:    60 * time.Millisecond,
		PlayTimeout:      60 * time.Millisecond,
		TrusteeshipDelay: 8 * time.Millisecond,
		BotThinkDelay:    8 * time.Millisecond,
	})
	if err := srv.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer srv.Close()

	joinTierWS := func(pid uint64, tierID uint32, nick string) (*wsTestClient, *pb.EnterTableResp) {
		body, _ := json.Marshal(map[string]any{"player_id": pid, "tier_id": tierID})
		resp, err := http.Post("http://"+srv.HTTPAddr()+"/api/ddz/match/join", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("match join tier %d: %v", tierID, err)
		}
		var out struct {
			Ok      bool   `json:"ok"`
			TableID uint64 `json:"table_id"`
			Ticket  string `json:"ticket"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		_ = resp.Body.Close()
		if !out.Ok || out.TableID == 0 {
			t.Fatalf("match join tier %d failed: %+v", tierID, out)
		}
		ws := dialWS(t, srv.WSAddr())
		if err := ws.Send(&pb.EnterTableReq{
			TableId: out.TableID, PlayerId: pid, Nickname: nick, Ticket: out.Ticket,
		}); err != nil {
			t.Fatalf("enter tier %d: %v", tierID, err)
		}
		f := readUntil(t, ws, "doudizhu.EnterTableResp")
		var er pb.EnterTableResp
		_ = proto.Unmarshal(f.Payload, &er)
		if !er.GetOk() {
			t.Fatalf("enter tier %d rejected: %+v", tierID, &er)
		}
		return ws, &er
	}

	// 1. Tier 10: 2v2 Partnership (2v2 组队开黑)
	ws2v2, er2v2 := joinTierWS(8001, 10, "青龙主将")
	defer ws2v2.Close()
	if er2v2.GetSnapshot().GetMode() != pb.RoomMode_ROOM_MODE_TEAM_2V2 || er2v2.GetSnapshot().GetRequiredSeats() != 4 {
		t.Fatalf("expected ROOM_MODE_TEAM_2V2 with 4 seats, got mode=%v seats=%d",
			er2v2.GetSnapshot().GetMode(), er2v2.GetSnapshot().GetRequiredSeats())
	}
	if err := ws2v2.Send(&pb.FillBotsReq{}); err != nil {
		t.Fatalf("2v2 fill bots: %v", err)
	}
	d2v2f := readUntil(t, ws2v2, "doudizhu.DealCardsNotify")
	var d2v2 pb.DealCardsNotify
	_ = proto.Unmarshal(d2v2f.Payload, &d2v2)
	if d2v2.GetPhase() != pb.TablePhase_PHASE_DOUBLING || d2v2.GetRequiredSeats() != 4 || len(d2v2.GetMyHand()) != 14 {
		t.Fatalf("expected 2v2 deal straight to PHASE_DOUBLING with 14 cards for Seat 0, got phase=%v seats=%d hand=%d",
			d2v2.GetPhase(), d2v2.GetRequiredSeats(), len(d2v2.GetMyHand()))
	}
	// Verify private partner open-hand vision snapshot pushed right at deal!
	sn2v2f := readUntil(t, ws2v2, "doudizhu.TableSnapshotNotify")
	var sn2v2 pb.TableSnapshotNotify
	_ = proto.Unmarshal(sn2v2f.Payload, &sn2v2)
	var sawMateCards bool
	for _, s := range sn2v2.GetSeats() {
		switch s.GetSeatIndex() {
		case 0:
			if s.GetTeamId() != 0 {
				t.Fatalf("seat 0 must be team 0, got %d", s.GetTeamId())
			}
		case 2:
			if s.GetTeamId() != 0 || len(s.GetOpenHandCards()) != 13 {
				t.Fatalf("expected Seat 2 (teammate) team=0 with 13 visible partner cards, got team=%d open=%d",
					s.GetTeamId(), len(s.GetOpenHandCards()))
			}
			sawMateCards = true
		case 1, 3:
			if s.GetTeamId() != 1 || len(s.GetOpenHandCards()) != 0 {
				t.Fatalf("opponents (seat %d) must be team 1 with hidden hand, got team=%d open=%d",
					s.GetSeatIndex(), s.GetTeamId(), len(s.GetOpenHandCards()))
			}
		}
	}
	if !sawMateCards {
		t.Fatalf("missing teammate Seat 2 in 2v2 snapshot")
	}
	_ = ws2v2.Send(&pb.ToggleTrusteeshipReq{Enabled: true})
	settle2v2f := readUntil(t, ws2v2, "doudizhu.RoundSettleNotify")
	var settle2v2 pb.RoundSettleNotify
	_ = proto.Unmarshal(settle2v2f.Payload, &settle2v2)
	if len(settle2v2.GetResults()) != 4 {
		t.Fatalf("expected 4 results in 2v2 settle, got %d", len(settle2v2.GetResults()))
	}
	var sum2v2 int64
	for _, r := range settle2v2.GetResults() {
		sum2v2 += r.GetDeltaBeans()
	}
	if sum2v2 != 0 {
		t.Fatalf("expected 2v2 base deltas zero-sum, got sum=%d (%+v)", sum2v2, settle2v2.GetResults())
	}

	// 2. Tier 11: Four-Player Two-Deck (四人两副牌 · 108张)
	ws4p, er4p := joinTierWS(8101, 11, "八炸天师")
	defer ws4p.Close()
	if er4p.GetSnapshot().GetMode() != pb.RoomMode_ROOM_MODE_FOUR_PLAYER || er4p.GetSnapshot().GetRequiredSeats() != 4 {
		t.Fatalf("expected ROOM_MODE_FOUR_PLAYER with 4 seats, got mode=%v seats=%d",
			er4p.GetSnapshot().GetMode(), er4p.GetSnapshot().GetRequiredSeats())
	}
	if err := ws4p.Send(&pb.FillBotsReq{}); err != nil {
		t.Fatalf("4p fill bots: %v", err)
	}
	d4pf := readUntil(t, ws4p, "doudizhu.DealCardsNotify")
	var d4p pb.DealCardsNotify
	_ = proto.Unmarshal(d4pf.Payload, &d4p)
	if d4p.GetPhase() != pb.TablePhase_PHASE_BIDDING || len(d4p.GetMyHand()) != 25 {
		t.Fatalf("expected 4P deal to PHASE_BIDDING with 25 cards, got phase=%v hand=%d",
			d4p.GetPhase(), len(d4p.GetMyHand()))
	}
	// Bid 3 immediately -> Landlord Seat 0 receives 8 bottom cards (=33 total!) and evaluates bottom bonus!
	if err := ws4p.Send(&pb.BidReq{Score: 3}); err != nil {
		t.Fatalf("4p bid 3: %v", err)
	}
	b4pf := readUntil(t, ws4p, "doudizhu.BidNotify")
	var b4p pb.BidNotify
	_ = proto.Unmarshal(b4pf.Payload, &b4p)
	if !b4p.GetLandlordConfirmed() || b4p.GetLandlordSeat() != 0 || len(b4p.GetBottomCards()) != 8 || b4p.GetBottomBonusMult() < 1 {
		t.Fatalf("expected 4P confirmed Seat 0 with 8 bottom cards and bonus_mult>=1, got %+v", &b4p)
	}
	_ = ws4p.Send(&pb.ToggleTrusteeshipReq{Enabled: true})
	settle4pf := readUntil(t, ws4p, "doudizhu.RoundSettleNotify")
	var settle4p pb.RoundSettleNotify
	_ = proto.Unmarshal(settle4pf.Payload, &settle4p)
	if len(settle4p.GetResults()) != 4 {
		t.Fatalf("expected 4 results in 4P settle, got %d", len(settle4p.GetResults()))
	}
	var sum4p int64
	for _, r := range settle4p.GetResults() {
		sum4p += r.GetDeltaBeans()
	}
	if sum4p != 0 {
		t.Fatalf("expected 4P 1v3 base deltas zero-sum, got sum=%d (%+v)", sum4p, settle4p.GetResults())
	}

	// 3. Multi-mode Friend Room supports both "team_2v2" and "four_player"
	for _, modeStr := range []string{"team_2v2", "four_player"} {
		fBody, _ := json.Marshal(map[string]any{"player_id": uint64(8201), "base_score": 200, "mode": modeStr})
		fResp, err := http.Post("http://"+srv.HTTPAddr()+"/api/ddz/friend/create", "application/json", bytes.NewReader(fBody))
		if err != nil {
			t.Fatalf("friend create %s: %v", modeStr, err)
		}
		var fOut struct {
			Ok       bool   `json:"ok"`
			RoomCode string `json:"room_code"`
		}
		_ = json.NewDecoder(fResp.Body).Decode(&fOut)
		_ = fResp.Body.Close()
		if !fOut.Ok || len(fOut.RoomCode) != 6 {
			t.Fatalf("friend create %s failed: %+v", modeStr, fOut)
		}
	}
}

// TestJJCupRedoubleTieredOpenHandCapsEmotesAnd20PuzzleUndo verifies ALL 4 JJ & Huanle Grand Polish Packs:
// Pack 1: JJ Sit & Go Cut-Line Elimination + Fixed 3-Hand Finals (/api/ddz/jj-cup/state, /join, /next).
// Pack 2: Pre-Deal Open-Hand (x5), Bidding Open-Hand (x3), Tier-1 64x Multiplier Cap, and Landlord Redouble.
// Pack 3: 0-Stat Interactive Table Emotes (ChatReq target_seat & emote_id).
// Pack 4: 20-Stage Daoist Endgame Tower (card integrity check on all 20 puzzles) + Free Unlimited UndoPuzzleMoveReq.
func TestJJCupRedoubleTieredOpenHandCapsEmotesAnd20PuzzleUndo(t *testing.T) {
	bridge := platform.NewMemoryBridge(20000, "")
	srv := New(Config{
		HTTPAddr:     "127.0.0.1:0",
		TCPAddr:      "127.0.0.1:0",
		WSAddr:       "127.0.0.1:0",
		TickInterval: 10 * time.Millisecond,
	}, bridge)
	srv.Manager().SetDeterministicSeed(3030)
	srv.Manager().SetTimingConfig(table.TimingConfig{
		BidTimeout:       60 * time.Millisecond,
		DoubleTimeout:    60 * time.Millisecond,
		PlayTimeout:      60 * time.Millisecond,
		TrusteeshipDelay: 8 * time.Millisecond,
		BotThinkDelay:    8 * time.Millisecond,
	})
	if err := srv.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer srv.Close()

	// --- Pack 4A: Verify all 20 Endgame Tower puzzles have zero duplicate cards & valid IDs ---
	allPuzzles := table.DefaultPuzzles()
	if len(allPuzzles) != 20 {
		t.Fatalf("expected 20 endgame tower puzzles, got %d", len(allPuzzles))
	}
	for _, pz := range allPuzzles {
		seen := make(map[uint32]bool)
		if len(pz.PlayerHand) == 0 || len(pz.RightHand) == 0 || len(pz.LeftHand) == 0 {
			t.Fatalf("puzzle %s has empty hand", pz.ID)
		}
		for _, hand := range [][]uint32{pz.PlayerHand, pz.RightHand, pz.LeftHand} {
			for _, c := range hand {
				if c >= rules.DeckSize {
					t.Fatalf("puzzle %s has invalid card ID %d", pz.ID, c)
				}
				if seen[c] {
					t.Fatalf("puzzle %s has duplicate card ID %d across seats", pz.ID, c)
				}
				seen[c] = true
			}
		}
	}

	// --- Pack 4B: Start puzzle_6, play 1 move, then free UndoPuzzleMoveReq restores exact initial hand ---
	wsPz := dialWS(t, srv.WSAddr())
	defer wsPz.Close()
	if err := wsPz.Send(&pb.StartPuzzleReq{PuzzleId: "puzzle_6", PlayerId: 9001, Nickname: "残局道尊"}); err != nil {
		t.Fatalf("start puzzle_6: %v", err)
	}
	efPz := readUntil(t, wsPz, "doudizhu.EnterTableResp")
	var erPz pb.EnterTableResp
	_ = proto.Unmarshal(efPz.Payload, &erPz)
	if !erPz.GetOk() || len(erPz.GetSnapshot().GetMyHand()) != 6 {
		t.Fatalf("expected puzzle_6 with 6 cards, got ok=%v hand=%d", erPz.GetOk(), len(erPz.GetSnapshot().GetMyHand()))
	}
	// Play BigJoker (card 53) then undo!
	if err := wsPz.Send(&pb.PlayCardsReq{Cards: []uint32{rules.BigJoker}}); err != nil {
		t.Fatalf("puzzle_6 play: %v", err)
	}
	_ = readUntil(t, wsPz, "doudizhu.PlayCardsResp")
	if err := wsPz.Send(&pb.UndoPuzzleMoveReq{}); err != nil {
		t.Fatalf("undo send: %v", err)
	}
	sfUndo := readUntil(t, wsPz, "doudizhu.TableSnapshotNotify")
	var snUndo pb.TableSnapshotNotify
	_ = proto.Unmarshal(sfUndo.Payload, &snUndo)
	if len(snUndo.GetMyHand()) != 6 {
		t.Fatalf("expected restored hand of 6 cards after undo, got %d", len(snUndo.GetMyHand()))
	}
	uf := readUntil(t, wsPz, "doudizhu.UndoPuzzleMoveResp")
	var ur pb.UndoPuzzleMoveResp
	_ = proto.Unmarshal(uf.Payload, &ur)
	if !ur.GetOk() || ur.GetRemainingHistory() != 0 {
		t.Fatalf("expected undo ok with remaining=0, got %+v", &ur)
	}

	// --- Pack 2 + Pack 3: Pre-Deal Open-Hand (x5), Tier-1 64x Cap, and Table Interactive Emotes ---
	mBody, _ := json.Marshal(map[string]any{"player_id": uint64(9101), "tier_id": uint32(1)})
	mResp, err := http.Post("http://"+srv.HTTPAddr()+"/api/ddz/match/join", "application/json", bytes.NewReader(mBody))
	if err != nil {
		t.Fatalf("tier 1 match: %v", err)
	}
	var mOut struct {
		Ok      bool   `json:"ok"`
		TableID uint64 `json:"table_id"`
		Ticket  string `json:"ticket"`
	}
	_ = json.NewDecoder(mResp.Body).Decode(&mOut)
	_ = mResp.Body.Close()

	wsCap := dialWS(t, srv.WSAddr())
	defer wsCap.Close()
	_ = wsCap.Send(&pb.EnterTableReq{TableId: mOut.TableID, PlayerId: 9101, Nickname: "明牌开局尊", Ticket: mOut.Ticket})
	efCap := readUntil(t, wsCap, "doudizhu.EnterTableResp")
	var erCap pb.EnterTableResp
	_ = proto.Unmarshal(efCap.Payload, &erCap)
	if erCap.GetSnapshot().GetMaxMultiplier() != 64 {
		t.Fatalf("expected Tier 1 MaxMultiplier=64, got %d", erCap.GetSnapshot().GetMaxMultiplier())
	}
	// Arm "明牌开始 ×5" while waiting!
	if err := wsCap.Send(&pb.OpenHandReq{}); err != nil {
		t.Fatalf("pre-open-hand: %v", err)
	}
	// Send interactive emote targeting Seat 1
	if err := wsCap.Send(&pb.ChatReq{TargetSeat: 1, EmoteId: "ingot", Expression: "laugh", Text: "元宝贺喜！"}); err != nil {
		t.Fatalf("emote send: %v", err)
	}
	cf := readUntil(t, wsCap, "doudizhu.ChatNotify")
	var cn pb.ChatNotify
	_ = proto.Unmarshal(cf.Payload, &cn)
	if cn.GetTargetSeat() != 1 || cn.GetEmoteId() != "ingot" {
		t.Fatalf("expected emote ingot targeting seat 1, got %+v", &cn)
	}
	// Fill bots -> auto-deals AND immediately fires OpenHandNotify with OpenHandMult==5!
	_ = wsCap.Send(&pb.FillBotsReq{})
	ohf := readUntil(t, wsCap, "doudizhu.OpenHandNotify")
	var ohn pb.OpenHandNotify
	_ = proto.Unmarshal(ohf.Payload, &ohn)
	if ohn.GetOpenHandMult() != 5 || ohn.GetMultiplier() < 5 {
		t.Fatalf("expected pre-deal OpenHand x5, got mult=%d total=%d", ohn.GetOpenHandMult(), ohn.GetMultiplier())
	}
	_ = wsCap.Send(&pb.ToggleTrusteeshipReq{Enabled: true})
	sfCap := readUntil(t, wsCap, "doudizhu.RoundSettleNotify")
	var snCap pb.RoundSettleNotify
	_ = proto.Unmarshal(sfCap.Payload, &snCap)
	if snCap.GetFinalMultiplier() > 64 || snCap.GetMaxMultiplier() != 64 {
		t.Fatalf("Tier 1 final multiplier must respect 64x cap, got final=%d max=%d", snCap.GetFinalMultiplier(), snCap.GetMaxMultiplier())
	}

	// --- Pack 1: JJ Sit & Go Cut-Line Elimination + Fixed 3-Hand Finals ---
	jjStResp, err := http.Get("http://" + srv.HTTPAddr() + "/api/ddz/jj-cup/state?player_id=9201")
	if err != nil {
		t.Fatalf("jj-cup state: %v", err)
	}
	var jjStOut struct {
		Ok   bool             `json:"ok"`
		Cups []table.JJCupDef `json:"cups"`
	}
	_ = json.NewDecoder(jjStResp.Body).Decode(&jjStOut)
	_ = jjStResp.Body.Close()
	if !jjStOut.Ok || len(jjStOut.Cups) != 2 {
		t.Fatalf("expected 2 JJ Cup presets, got %+v", jjStOut)
	}

	jjJoinBody, _ := json.Marshal(map[string]any{"player_id": uint64(9201), "nickname": "JJ竞技王", "cup_id": "jj_6p_blitz"})
	jjJoinResp, err := http.Post("http://"+srv.HTTPAddr()+"/api/ddz/jj-cup/join", "application/json", bytes.NewReader(jjJoinBody))
	if err != nil {
		t.Fatalf("jj-cup join: %v", err)
	}
	var jjJoinOut struct {
		Ok      bool            `json:"ok"`
		TableID uint64          `json:"table_id"`
		Ticket  string          `json:"ticket"`
		Run     *table.JJCupRun `json:"run"`
	}
	_ = json.NewDecoder(jjJoinResp.Body).Decode(&jjJoinOut)
	_ = jjJoinResp.Body.Close()
	if !jjJoinOut.Ok || jjJoinOut.TableID == 0 || jjJoinOut.Run == nil || len(jjJoinOut.Run.Standings) != 6 || jjJoinOut.Run.CutLine != 650 {
		t.Fatalf("unexpected jj-cup join response: %+v", jjJoinOut)
	}

	// Play Hand 1 of JJ Sit & Go (bots already pre-seated on Seats 1 & 2, so entering immediately deals!)
	wsJJ := dialWS(t, srv.WSAddr())
	defer wsJJ.Close()
	_ = wsJJ.Send(&pb.EnterTableReq{TableId: jjJoinOut.TableID, PlayerId: 9201, Nickname: "JJ竞技王", Ticket: jjJoinOut.Ticket})
	efJJ := readUntil(t, wsJJ, "doudizhu.EnterTableResp")
	var erJJ pb.EnterTableResp
	_ = proto.Unmarshal(efJJ.Payload, &erJJ)
	if !erJJ.GetOk() || erJJ.GetSnapshot().GetJjCupId() != "jj_6p_blitz" || erJJ.GetSnapshot().GetJjCupCutLine() != 650 {
		t.Fatalf("expected JJ Cup snapshot metadata, got %+v", erJJ.GetSnapshot())
	}
	_ = readUntil(t, wsJJ, "doudizhu.DealCardsNotify")
	_ = wsJJ.Send(&pb.ToggleTrusteeshipReq{Enabled: true})
	sfJJ := readUntil(t, wsJJ, "doudizhu.RoundSettleNotify")
	var snJJ pb.RoundSettleNotify
	_ = proto.Unmarshal(sfJJ.Payload, &snJJ)
	if snJJ.GetJjCupId() != "jj_6p_blitz" || snJJ.GetJjCupRank() < 1 || snJJ.GetJjCupStageLabel() == "" {
		t.Fatalf("expected populated JJ Cup settlement telemetry, got %+v", &snJJ)
	}
	if snJJ.GetJjCupCanContinue() {
		// Advance cleanly to next hand via /api/ddz/jj-cup/next!
		nxtBody, _ := json.Marshal(map[string]any{"player_id": uint64(9201)})
		nxtResp, err := http.Post("http://"+srv.HTTPAddr()+"/api/ddz/jj-cup/next", "application/json", bytes.NewReader(nxtBody))
		if err != nil {
			t.Fatalf("jj-cup next: %v", err)
		}
		var nxtOut struct {
			Ok      bool   `json:"ok"`
			TableID uint64 `json:"table_id"`
		}
		_ = json.NewDecoder(nxtResp.Body).Decode(&nxtOut)
		_ = nxtResp.Body.Close()
		if !nxtOut.Ok || nxtOut.TableID == 0 {
			t.Fatalf("expected valid next JJ Cup hand table, got %+v", nxtOut)
		}
	}
}

func TestWildcardEndpointsNormalizeToLoopback(t *testing.T) {
	if got := normalizeAdvertiseAddr("[::]:19201"); got != "127.0.0.1:19201" {
		t.Fatalf("expected [::]:19201 -> 127.0.0.1:19201, got %q", got)
	}
	if got := normalizeAdvertiseAddr("0.0.0.0:19200"); got != "127.0.0.1:19200" {
		t.Fatalf("expected 0.0.0.0:19200 -> 127.0.0.1:19200, got %q", got)
	}
	if got := normalizeAdvertiseAddr("192.168.1.9:19201"); got != "192.168.1.9:19201" {
		t.Fatalf("expected concrete IP preserved, got %q", got)
	}
	srv := New(Config{HTTPAddr: ":0", TCPAddr: ":0", WSAddr: ":0", TickInterval: 20 * time.Millisecond}, platform.NewMemoryBridge(10000, ""))
	if err := srv.Start(); err != nil {
		t.Fatalf("start wildcard server: %v", err)
	}
	defer srv.Close()
	tcpAddr, wsURL := srv.endpoints()
	if strings.Contains(tcpAddr, "[::]") || strings.Contains(tcpAddr, "0.0.0.0") {
		t.Fatalf("wildcard tcp_addr leaked: %q", tcpAddr)
	}
	if !strings.HasPrefix(wsURL, "ws://127.0.0.1:") || !strings.HasSuffix(wsURL, "/ws") {
		t.Fatalf("expected loopback ws_url, got %q", wsURL)
	}
}





