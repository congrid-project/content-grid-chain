# verifierd（off-chain）——链驱动的发布者核验

术语说明：这里的 `verifierd` 服务于 ConGrid 的 `verifier` 角色，不是 Cosmos 共识验证人（`validator`）进程。

`verifierd` 是一个链下代理。它会投递链上指定的 drand round，并**轮询链上的 assignment**，等待计划开始时间，核验内容，然后通过 commit-reveal 将结果提交到链上。独立的 `drand-relayer` 已移除。

## 它做什么

- 查询 `DrandRequirement`，仅抓取并提交链上当前指定且尚未满足的 drand round。
- 通过注册表查询 `VerifierAssignments`，为自己的 `verifier_address` 拉取 assignment。
  - 新注册的 publisher 会排到**下一轮**，不会在当前轮立即核验。
- 在发交易前，本地验证 assignment 的确定性（round seed + domain => 期望开始时间）。
  - seed 来源锚定于链元数据：`chain_id`、`round_start`、`anchor_height`、`anchor_hash`。
  - `RoundMeta` 还会公开 `verifier_set_hash` / `verifier_set_size`，便于审计 assignment 输入。
- 等待每个 assignment 的 `startAt` 到来。
- 核验 publisher 首页；若满足以下条件，则判定 **pass**：
  - 页面可访问（HTTP 2xx/3xx）。
  - 首页包含 **Congrid 成员标识**：
    - `<a href="https://congrid.net" rel="nofollow">`（或 `https://www.congrid.net/`），且不带 query / fragment。`rel="nofollow"` 仅为 HTML 输出约定，不是验证条件，链上和 verifierd 均不检查该属性。
    - `<a>` 内包裹 `<img>`。
    - `<img src>` 来自 `https://congrid.net/...`，并带有 `publisher=<domain>` 和 `wallet=<verification_owner>`。
    - 普通轮次的 `verification_owner` 是当前 owner；重注册轮次则是待验证的新 owner。只有页面中的钱包与 assignment 快照完全一致才会通过。
- 租赁链接和相似网站链接不改变上述 publisher 活跃判定；相似网站链接仅影响奖励比例。
- 通过 `content-grid-d verifier commit ...` 提交 commit。
- 等待 reveal window 打开后，通过 `content-grid-d verifier reveal ...` 提交 reveal。

> assignment 节奏由链上参数控制：`round_interval_seconds`、`assignment_delay_max_seconds`、`submission_window_seconds`、`commit_window_seconds`。
> - 当 `round_interval_seconds >= 3600` 时，assignment 的开始时间会落在该轮内部的确定性**分钟槽位（0–59）**。
> - 在更短的 dev/e2e 轮次中，开始时间使用受 `assignment_delay_max_seconds` 约束的确定性秒偏移。

## 配置

复制并编辑：

```bash
cp offchain/verifierd/config.example.json offchain/verifierd/config.json
```

关键字段：

- `grpc_addr`：链 gRPC 端点（默认 `127.0.0.1:9090`）
- `verifier_address`：verifier 的 bech32 地址（`congrid1...`）
- `state_dir`：pending commit/reveal 状态目录，用来持久化 nonce，避免进程重启或 tx 等待超时后无法 reveal
- `poll_interval_seconds`：轮询 assignment 的间隔
- `verify_scheme`：`https`（默认）；本地开发可用 `http`
- `commit_start_buffer_seconds`：assignment 开始后等待多久再提交 commit，用来避开区块时间略早于本机时间的边界问题
- `commit_window_seconds`：verifierd 调度使用的本地 commit window，必须与链上参数对齐
- `round_interval_seconds`：本地确定性校验使用的预期轮次间隔（默认 `3600`）
- `assignment_delay_max_seconds`：本地确定性校验使用的最大 assignment 延迟（默认等于 `round_interval_seconds`）
- `disable_assignment_check`：设为 `true` 可跳过 verifierd 的本地确定性校验（默认 `false`）
- `retry_backoff_seconds`：commit/reveal 遇到 sequence mismatch、窗口未打开、tx 等待超时等可重试错误后的退避时间
- `tx_inclusion_timeout_seconds`：提交交易后等待进块并检查 tx `code` 的最长时间
- `drand`：内置 drand 投递配置
  - `disabled`：是否关闭本实例的投递职责；不影响 assignment 核验
  - `api_base_url`、`request_timeout_seconds`
  - `relay_stagger_seconds`：确定性主投递者之后，每个后备排名的等待间隔（默认 `60`）
  - `relay_max_delay_seconds`：后备等待上限（默认 `180`）；达到后优先保证可用性
  - `fee_granter`：可选的 drand 消息手续费代付账户
- `submit`：`content-grid-d` 的交易提交配置
  - `binary`
  - `node`、`from`、`keyring_backend`、`keyring_dir`、`keyring_passphrase_env`、`home`
  - `gas`、`gas_adjustment`、`fees`、`gas_prices`、`fee_granter`、`broadcast_mode`、`yes`

生产建议使用 `gas=250000`、`fees=""`、`gas_prices="0.001ucongrid"`。
这会按节点最低 gas price 支付约 `250ucongrid/tx`，而不是固定支付
`5000ucongrid/tx`。如果验证人节点配置了更高的 `minimum-gas-prices`，这里也必须
相应提高。`fees` 和 `gas_prices` 不可同时非空。

drand 的链上参数、严格验签、指定 round 算法及 feegrant 建议见 `docs/drand-zh.md`。
关于是否把进程并入链节点的边界与推荐方案，见
[`verifierd-node-integration-zh.md`](verifierd-node-integration-zh.md)。

如果是容器里的无人值守部署，并且使用 `keyring_backend=file`，请把 `submit.keyring_passphrase_env` 设置为一个环境变量名；该环境变量的值就是 keyring 口令。

## 运行

Windows 二进制、离线安装器和原生状态控制 GUI，见 [Windows Verifier 指南](verifier-windows-zh.md)。

### 一键脚本（Linux/macOS，无 Docker）

脚本会在本机完成构建、key 检查/导入、配置生成和启动：

```bash
cp /path/to/verifier.mnemonic ~/.congrid-verifier.mnemonic
printf '%s\n' '<keyring-passphrase>' > ~/.congrid-verifier.pass
chmod 600 ~/.congrid-verifier.mnemonic ~/.congrid-verifier.pass

cat > .env.verifier <<'EOF'
CONGRID_NODE_RPC_URL=tcp://127.0.0.1:26657
CONGRID_NODE_GRPC_ADDR=127.0.0.1:9090
CONGRID_VERIFIER_KEY_NAME=verifier-key
CONGRID_VERIFIER_KEYRING_BACKEND=file
CONGRID_VERIFIER_KEY_MNEMONIC_FILE=$HOME/.congrid-verifier.mnemonic
CONGRID_VERIFIER_KEYRING_PASSPHRASE_FILE=$HOME/.congrid-verifier.pass
EOF

./scripts/verifier-oneclick.sh --env .env.verifier start
./scripts/verifier-oneclick.sh status
./scripts/verifier-oneclick.sh logs
```

默认行为：

- 构建 `bin/content-grid-d` 和 `bin/verifierd`
- 生成 `offchain/verifierd/config.json`
- 后台启动 `verifierd`，日志写入 `logs/verifierd.out`，PID 写入 `logs/verifierd.pid`
- 如果 key 不存在且未提供 mnemonic，会创建新 key，并把创建输出保存到 `logs/verifier-key.created-key.json`

停止或重启：

```bash
./scripts/verifier-oneclick.sh stop
./scripts/verifier-oneclick.sh restart
```

可选：提交 verifier bond（账户需要已有可用余额）：

```bash
CONGRID_VERIFIER_BOND_AMOUNT=1000000 \
./scripts/verifier-oneclick.sh --env .env.verifier bond
```

立即轮询一次（并等待已经开始的 assignment window）：

```bash
go run ./offchain/verifierd --config offchain/verifierd/config.json --once
```

常驻模式：

```bash
go run ./offchain/verifierd --config offchain/verifierd/config.json
```

`GET /readyz` 会公开当前 `drand_relay_rank`、`drand_relay_total` 和
`drand_relay_not_before_unix`，便于区分“本实例正在按后备顺序等待”和真正的投递故障。
