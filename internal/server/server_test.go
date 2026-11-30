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

	// 5. All 3 submit double choices (seat 1 via WebSocket doubles x2)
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


