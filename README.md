# 道友请出牌 · 独立联机斗地主服务端 (`lhl-java/doudizhu-server`)

本仓库是完全独立的 **多人联机斗地主服务端（Go）**，不依赖上游 `xuanming-server-mmo` 的 `cpp/nodes/battle`、`cpp/nodes/scene` 或 C++ 第三方子模块，支持 **PC / Android / iOS / WebGL / 微信小游戏** 五端跨端同桌联机。

## 暴露端口

| 协议 | 默认端口 | 用途 |
|---|---|---|
| HTTP / JSON | `:18082` | `/healthz`、场次列表 `/api/ddz/tiers`、匹配开桌 `/api/ddz/match/join`、好友房 `/api/ddz/friend/create` & `/join` |
| 原生 TCP | `:19200` | PC / Android / iOS 原生二进制 Muduo Protobuf 长连接 |
| 二进制 WebSocket | `:19201/ws` | 微信小游戏 / WebGL（生产由 Nginx 443 WSS 终结）及全平台统一 WebSocket |

## 与底座解耦方式

- 通过 `internal/platform.Bridge` 对接上游 `xuanming-server-base`（生产传 `-platform-url` 接账号/欢乐豆账本与 `-ticket-secret` 验 HMAC 牌桌票据；本地默认启用 `MemoryBridge`，零中间件即可起服联调）。
- 协议源单一真相：`proto/doudizhu/doudizhu.proto`，在父仓运行 `.\scripts\sync-proto.ps1` 同步生成 Go 与 Unity C# 代码。

## 本地运行与测试

```powershell
# 运行全部牌型单测与 3 人跨端（TCP+WebSocket 混合 + 断线重连）联机集成测试
go test -v ./...

# 启动独立联机斗地主牌桌服
go run ./cmd/ddz-battle
```
