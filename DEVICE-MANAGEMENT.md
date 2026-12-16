# 设备管理（v3.11.0 分支）

客户端列表中的「设备」是已登记 HWID / 配额，不是在线人数。点开查看设备。未启用网关时，仍按原版订阅规则登记，支持删除、清空，不推测在线状态。分页查询按当前页订阅 ID 批量计数。

## 隔离验证

只在独立实例、独立数据库、独立测试域名验证。启动新版本会自动为 client_hwids 增加字段，切勿与其他实例共用数据库。网关默认关闭，不需要更改现有服务。

1. 在测试面板中新建专用的本地 VLESS WS 入站，明文 WS、无额外加密、无 Early Data，监听回环，路径例如 /devices。通过面板主机设置让订阅公布测试域名、外部 TLS 和端口 443、相同路径。每个测试账号设置正的 HWID 限制，使用独立订阅和标准 UUID，只关联此入站。共享订阅、多入站绑定及无限额账号不适用于该网关。
2. 仅为测试实例设置 XUI_DEVICE_INBOUND（入站数字 ID）及 XUI_DEVICE_PORT（空闲的回环端口，例如 19090）。进程启动时读取一次入站路径及端口。Caddy、面板和 Xray 须在同一网络命名空间；宿主机 Caddy 不能直接访问容器内的回环监听。不要将网关或 Xray 直接暴露公网。
3. 测试 Caddy 站点的 WS 路由示例（直接接收客户端连接）：

```caddyfile
handle /devices {
    reverse_proxy 127.0.0.1:19090 {
        header_up X-Device-Source {remote_host}
    }
}
```

订阅仍由测试面板的订阅服务提供，保留 X-HWID，禁止共享缓存。若 Caddy 前还有代理，上述地址是最近一跳；只有明确配置可信代理后才可采用其解析的客户端地址。来源 IP 只用于展示。不能再为此入站保留绕过网关的代理路径。

4. 用支持 X-HWID 的客户端更新订阅。原始、JSON、Clash 订阅中的账号 UUID 被替换成每个登记独有的随机 UUID。旧账号链接、手动复制的账号二维码不能通过网关。网关在 WS 二进制流起始处验证设备 UUID，再将其替换为账号 UUID 交给 Xray；原账号配额与流量归集仍由 Xray 管理。只支持标准 VLESS v0、单机单网关，不支持多副本共享会话。
5. 点开设备并刷新。连接数是网关当前持有的会话，非物理设备数或 Xray 认证结果；展示最近握手地址、时间及已关闭会话的双向 WS 载荷累计值（含协议头，非计费依据）。断开允许自动重连；封禁保留名额并拒绝该登记再次使用；解绑释放名额，旧 UUID 作废，原订阅仍可重新登记。解绑及账号变更按 5 秒周期复核；封禁和断开直接通知本进程连接。保护数据库及备份，内含凭据和来源地址。

HWID 由客户端提供，并非硬件证明；复制同一设备配置仍会共用同一登记。不要用 IP、并发连接数或 HWID 数量认定物理设备数量。上线前需在隔离环境验证目标客户端、负载、数据库写入及网络拓扑，另行安排迁移；此分支不自动部署。

## Tests

```sh
go test ./internal/devicews ./internal/sub ./internal/web/service ./internal/web/controller -run 'Gateway|Hwid|ClientGetBySubID'
TEST_CADDY=/absolute/path/to/caddy TEST_XRAY=/absolute/path/to/xray go test ./internal/sub -run '^TestDeviceLoopback$' -count=1
```

The optional test uses temporary SQLite, local Caddy (admin off), real Xray and a TCP echo service on ephemeral loopback ports. It checks source-header replacement, payload transfer and disconnection. It never uses the system service manager.
