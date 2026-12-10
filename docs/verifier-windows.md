# Windows Verifier

Use the amd64 package on Windows 10/11 x64 and the separate arm64 package on Windows ARM64. The offline installer includes `verifierd.exe`, `content-grid-d.exe`, and a native Win32 `verifier-gui.exe`. Go, Docker, WSL and administrator rights are not required.

## Install and configure

1. Compare `Get-FileHash .\congrid-verifier-windows-amd64-setup.exe -Algorithm SHA256` with the supplied `.sha256` file.
2. Run the setup executable, install, and open the controller. Programs are installed under `%LOCALAPPDATA%\Programs\Congrid Verifier`.
3. Supply a synchronized chain node's gRPC `host:port` and RPC `tcp://host:26657` or HTTP/HTTPS address. Defaults refer to a local node. This package does not install or synchronize a chain node. The indexer URL is optional.
4. Import a backed-up wallet mnemonic under a wallet name. If the name already exists, choose Save to load its address. Recovery uses the CLI's default BIP44 derivation; import wallets with custom paths or BIP39 passphrases using the CLI first.
5. Confirm the address and save. Fund transaction fees and complete on-chain verifier registration/bonding separately; the GUI does not submit registration, bonding, or transfer transactions.
6. Start. Ready means recent chain polling succeeded, not that the account is funded or eligible for assignments. Check on-chain state and logs as well.

The `os` keyring uses the signed-in user's Windows Credential Manager. Recovery supplies the mnemonic through standard input, clears the field immediately and never stores it in a file, command argument, config or log. Keep your own offline wallet backup and run as the same Windows user.

## Operation

The controller shows uptime, last successful poll, consecutive errors, assignment counts, pending reveals, drand delivery and error reasons. It refreshes every three seconds and displays the last 48 KiB of logs. Start, stop, restart and refresh are available.

Minimize to keep working. Closing the window prompts and stops verifierd. This is a user-session application, not a Windows service: it stops on sign-out, shutdown or controller exit. It does not restart automatically after a crash. The optional Start at sign-in setting launches the minimized controller and starts verifierd when the current user signs in.

Stop requests cancellation and waits up to 20 seconds, then terminates the managed process tree with a warning if necessary. Persisted pending reveals remain available to existing recovery logic. Downtime can still miss on-chain reveal deadlines.

Stop before editing settings. Advanced JSON options (gas, drand, timing) survive GUI saves; the GUI fixes its state directory and uses the OS keyring. Health must listen on loopback, default `127.0.0.1:9200`. No inbound firewall opening is needed. Choose another loopback port if occupied.

Configuration, client home, pending state and logs are under `%LOCALAPPDATA%\Congrid\Verifier`. Logs rotate at startup when larger than 10 MiB; monitor disk usage during long uninterrupted runs.

## Upgrade, uninstall and portable use

Exit the existing controller before upgrading. Wallet, config and pending state are retained. Uninstall through Windows Installed apps or `uninstall.exe --uninstall`; program files, shortcuts and sign-in startup are removed, while wallet credentials and the data directory remain. The small uninstall helper remains in the user's temporary directory for OS cleanup.

The portable ZIP runs directly and uses the same data directory. Installed and portable controllers cannot run simultaneously. Disable sign-in startup before deleting a portable copy.

Silent installation: `congrid-verifier-windows-amd64-setup.exe --silent --no-launch`. Silent uninstall: `uninstall.exe --uninstall --silent`; cleanup completes asynchronously after the original image exits.

These builds have no Authenticode signature. Windows may report an unknown publisher. Compare download SHA256 checksums; internal checksums detect corruption and do not authenticate the publisher.

## Build and validate

```sh
python3 scripts/build-windows-release.py --arch amd64 --output dist/windows
python3 scripts/build-windows-release.py --arch arm64 --output dist/windows
```

Requires the repository's Go version and Python 3; cross-compilation from macOS/Linux is supported. Outputs an offline setup EXE, portable ZIP and checksums. `BUILD-INFO.json` identifies source commit, dirty state, version and target.

Windows acceptance: install; import a test wallet; save; start against an unreachable node and verify not-ready feedback; stop and verify process exit; connect to a test chain and verify Ready/assignment/drand data; restart with pending state; verify single-instance behavior; test sign-in startup; upgrade/uninstall after exiting; verify retained data. Use test wallets for acceptance.
