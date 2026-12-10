# Windows Verifier

适用 Windows 10/11 x64；ARM64 使用单独的 arm64 安装包。无需 Go、WSL、Docker 或管理员权限。安装器包含 `verifierd.exe`、`content-grid-d.exe` 和原生 `verifier-gui.exe`，运行时不下载二进制。

## 安装和首次配置

1. 校验下载文件：PowerShell 执行 `Get-FileHash .\congrid-verifier-windows-amd64-setup.exe -Algorithm SHA256`，与同名 `.sha256` 文件比较。
2. 双击 `congrid-verifier-windows-amd64-setup.exe`，点击安装，然后打开 GUI。程序目录为 `%LOCALAPPDATA%\Programs\Congrid Verifier`。
3. 填写已有、已同步链节点的 gRPC 地址（`host:port`）和 RPC 地址（`tcp://host:26657` 或 HTTP/HTTPS）。默认是本机节点；安装器不会安装或同步链节点。Indexer 是可选项。
4. 填写钱包名称，导入你已备份的钱包助记词。名称已存在时，直接点击“保存配置”读取钱包地址。默认 BIP44 路径与 `content-grid-d keys add --recover` 一致，不支持 GUI 内设置额外 BIP39 passphrase 或自定义派生路径；这些钱包请先用 CLI 导入。
5. 确认显示的地址正确，点击“保存配置”。启动前需有可用手续费余额，且已在链上注册 verifier 并完成所需质押；GUI 不会自动发起注册、质押或转账。
6. 点击“启动”。“运行正常 / Ready”表示最近链上轮询成功；“运行中，尚未就绪”会给出连接或 drand 等错误原因。Ready 不代表账户一定具备任务资格或足够余额，请结合链上注册状态及日志判断。

钱包使用当前用户的 Windows Credential Manager（`--keyring-backend os`），不保存明文助记词文件。助记词经子进程标准输入导入，导入框立即清空，不放入命令参数、配置或日志。仍需自行保管离线备份。不要以其他用户身份运行控制器。

## 状态与控制

- 显示运行时长、最近成功轮询、连续错误、扫描任务数、执行中任务、待揭示数量及 drand round/pending/submitted。
- 启动、停止、重启、手动刷新；每三秒自动刷新状态和最近 48 KB 日志。单次健康请求超时两秒。
- 最小化窗口后继续运行；关闭窗口会提示并停止 verifier。此版本是用户会话程序，注销、关机或退出 GUI 后不会继续运行，不是 Windows 服务。崩溃后不会自动重启；可重新打开 GUI 启动，已有 pending state 会保留。
- 可勾选“登录 Windows 后自动启动”，在当前用户登录时打开最小化 GUI 并启动 verifier。
- 停止时先请求 daemon 取消工作，最多等待 20 秒；超时会终止其进程树并提示。已有 pending commit/reveal 文件保留，重启时由现有恢复逻辑处理。长时间停机仍可能错过链上 reveal 窗口。
- 运行期间不能在 GUI 内修改配置。停止后可点击“高级配置 JSON”编辑 gas、drand、轮询周期等高级选项；GUI 保存时保留这些字段。GUI 管理固定的状态目录和 `os` keyring 后端。
- 健康接口必须绑定回环 IP（默认 `127.0.0.1:9200`），不需要放开入站防火墙端口。如果端口已被其他进程占用，先停止该进程或改用其他回环端口。

数据目录 `%LOCALAPPDATA%\Congrid\Verifier` 包含 `config.json`、`wallet\` 客户端配置、`state\` 待揭示状态、`verifierd.log` 和可选的上一份 `.log.1`。日志在启动时超过 10 MiB 才轮转；长期运行请留意磁盘占用。

## 升级、卸载与便携包

升级前退出现有 GUI，再运行新安装器；保留配置、钱包与 pending state。可通过 Windows“已安装的应用”卸载，或运行安装目录里的 `uninstall.exe --uninstall`。卸载清除程序、快捷方式和自动启动项，保留钱包、配置、日志与 pending state；凭据管理器中的密钥不会自动删除。卸载辅助程序会留在用户临时目录，供 Windows 清理。

便携 ZIP 包可直接解压运行 `verifier-gui.exe`，仍使用上述数据目录。安装版与便携版不能同时运行。只有安装版注册卸载项；便携版删除前先在 GUI 关闭登录自动启动。

静默安装：`congrid-verifier-windows-amd64-setup.exe --silent --no-launch`。静默卸载：`uninstall.exe --uninstall --silent`，卸载助手在原进程退出后异步完成清理。

当前构建未做 Authenticode 签名，Windows 可能显示未知发布者。请核对下载文件的 SHA256；内置哈希检查用于检测损坏，不能替代发布者签名。

## 从源码构建与验收

```sh
python3 scripts/build-windows-release.py --arch amd64 --output dist/windows
python3 scripts/build-windows-release.py --arch arm64 --output dist/windows
```

需要仓库指定版本 Go 和 Python 3；可在 macOS/Linux 交叉编译。输出单文件离线安装器、便携 ZIP 和各自 SHA256。`BUILD-INFO.json` 记录版本、源码提交、是否有未提交改动及目标平台。

在 Windows 上验收：安装；导入测试钱包；保存配置；启动到错误节点确认 UI 显示 not ready；停止并确认进程退出；接入测试链确认 Ready、任务与 drand 数据；有 pending reveal 时重启并检查恢复；验证重复打开被阻止；启用登录启动并重新登录；退出后升级和卸载，确认数据仍在。真实资金钱包不用于验收。
