// The release builder appends a verified ZIP payload to this small installer.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	desktop "content-grid-chain/internal/verifierdesktop"
	"content-grid-chain/internal/winui"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\CongridVerifier`

func main() {
	silent := flag.Bool("silent", false, "install without a window")
	noLaunch := flag.Bool("no-launch", false, "do not open the controller after install")
	uninstall := flag.Bool("uninstall", false, "uninstall while preserving wallet and pending state")
	remove := flag.Bool("remove", false, "internal: uninstall from a temporary copy")
	waitPID := flag.Uint("wait-pid", 0, "internal: wait for original uninstaller")
	flag.Parse()
	if os.Getenv("LOCALAPPDATA") == "" || os.Getenv("APPDATA") == "" {
		winui.Error("Windows user profile is unavailable")
		os.Exit(1)
	}
	if *uninstall || *remove {
		if !*silent && !*remove {
			w, err := winui.New("Congrid Verifier — Uninstall", 650, 260)
			if err != nil {
				winui.Error(err.Error())
				os.Exit(1)
			}
			if !w.Confirm("卸载 Congrid Verifier？钱包、配置和待揭示状态将保留。\nUninstall Congrid Verifier? Wallet, configuration and pending state will be kept.") {
				return
			}
		}
		if !*remove {
			if err := dispatchUninstall(*silent); err != nil {
				winui.Error(err.Error())
				os.Exit(1)
			}
			return
		}
		if *waitPID != 0 {
			if p, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(*waitPID)); err == nil {
				windows.WaitForSingleObject(p, 15000)
				windows.CloseHandle(p)
			}
		}
		if err := uninstallApp(); err != nil {
			winui.Error(err.Error())
			os.Exit(1)
		}
		if !*silent {
			winui.Error("已卸载程序。数据仍保留在 / Data retained at:\n" + desktop.DataDir())
		}
		return
	}
	if *silent {
		if err := install(false); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		if !*noLaunch {
			launch()
		}
		return
	}
	w, err := winui.New("Congrid Verifier — Setup", 690, 385)
	if err != nil {
		winui.Error(err.Error())
		os.Exit(1)
	}
	w.Label("Congrid Verifier for Windows", 24, 20, 630, 35)
	w.Label("安装 verifierd、交易签名客户端和原生状态控制 GUI。\r\nInstall verifierd, the signing client and a native desktop controller.", 24, 67, 630, 60)
	w.Label("按当前用户安装，无需管理员权限 / Current user, no administrator required", 24, 140, 630, 28)
	w.Edit(desktop.InstallDir(), 10, 24, 177, 630, 30, 0x0800)
	w.Label("钱包、配置、日志与待揭示状态独立保存在：\r\n"+desktop.DataDir(), 24, 221, 630, 52)
	shortcut := w.Control("BUTTON", "创建桌面快捷方式 / Desktop shortcut", 11, 24, 283, 415, 26, 0x10003)
	winui.Check(shortcut, true)
	button := w.Button("安装 / Install", 12, 475, 280, 180, 38)
	working := false
	complete := false
	w.OnClose = func() bool { return !working }
	w.OnClick = func(id int) {
		if id != 12 || working {
			return
		}
		if complete {
			w.Close()
			launch()
			return
		}
		working = true
		winui.Enable(button, false)
		winui.Enable(shortcut, false)
		winui.SetText(button, "安装中 / Installing…")
		desktopShortcut := winui.Checked(shortcut)
		go func() {
			err := install(desktopShortcut)
			w.Post(func() {
				working = false
				winui.Enable(button, true)
				if err != nil {
					winui.Enable(shortcut, true)
					winui.SetText(button, "重试 / Retry")
					w.Info(err.Error())
					return
				}
				complete = true
				winui.SetText(button, "打开 / Open")
				w.Info("安装完成。请导入已有钱包、保存节点配置，然后启动 verifier。\nInstalled. Import your wallet, save node settings, then start verifier.")
			})
		}()
	}
	w.Run(false)
}

func install(desktopShortcut bool) error {
	lock, err := desktop.Lock(desktop.DataDir())
	if err != nil {
		return fmt.Errorf("请先退出正在运行的 Congrid Verifier 窗口。\nClose the running Congrid Verifier window first: %w", err)
	}
	defer windows.CloseHandle(lock)
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	f, err := os.Open(exe)
	if err != nil {
		return err
	}
	defer f.Close()
	z, baseSize, err := desktop.OpenPayload(f)
	if err != nil {
		return err
	}
	installDir := desktop.InstallDir()
	parent := filepath.Dir(installDir)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".congrid-stage-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	m, err := desktop.Extract(z, stage)
	if err != nil {
		return err
	}
	if m.Arch != runtime.GOARCH {
		return fmt.Errorf("installer architecture mismatch: %s / %s", m.Arch, runtime.GOARCH)
	}
	for _, name := range []string{"verifier-gui.exe", "verifierd.exe", "content-grid-d.exe"} {
		if _, err := os.Stat(filepath.Join(stage, name)); err != nil {
			return err
		}
	}
	// Install just the PE bootstrap as the uninstaller, without duplicating payload.
	u, err := os.Create(filepath.Join(stage, "uninstall.exe"))
	if err != nil {
		return err
	}
	_, err = io.Copy(u, io.NewSectionReader(f, 0, baseSize))
	closeErr := u.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	backup := installDir + ".previous"
	if _, err := os.Stat(backup); err == nil {
		return fmt.Errorf("previous installation backup exists; inspect and remove %s before retrying", backup)
	}
	hadOld := false
	if _, err := os.Stat(installDir); err == nil {
		if err := os.Rename(installDir, backup); err != nil {
			return fmt.Errorf("close all verifier programs before upgrading: %w", err)
		}
		hadOld = true
	}
	if err := os.Rename(stage, installDir); err != nil {
		if hadOld {
			os.Rename(backup, installDir)
		}
		return err
	}
	if err := register(m.Version, desktopShortcut); err != nil {
		os.RemoveAll(installDir)
		if hadOld {
			os.Rename(backup, installDir)
		}
		return fmt.Errorf("installation rolled back: %w", err)
	}
	if hadOld {
		if err := os.RemoveAll(backup); err != nil {
			return fmt.Errorf("installed, but could not remove previous version: %w", err)
		}
	}
	return nil
}

func shortcuts() (string, string) {
	return filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs", "Congrid Verifier.lnk"), filepath.Join(desktopPath(), "Congrid Verifier.lnk")
}

func desktopPath() string {
	// Honor OneDrive/folder redirection rather than assuming USERPROFILE/Desktop.
	p, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
	if err == nil {
		return p
	}
	return filepath.Join(os.Getenv("USERPROFILE"), "Desktop")
}

func register(version string, desktopShortcut bool) error {
	dir := desktop.InstallDir()
	exe := filepath.Join(dir, "verifier-gui.exe")
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	for key, value := range map[string]string{"DisplayName": "Congrid Verifier", "DisplayVersion": version, "Publisher": "Content Grid", "InstallLocation": dir, "DisplayIcon": exe, "UninstallString": syscall.EscapeArg(filepath.Join(dir, "uninstall.exe")) + " --uninstall", "QuietUninstallString": syscall.EscapeArg(filepath.Join(dir, "uninstall.exe")) + " --uninstall --silent"} {
		if err := k.SetStringValue(key, value); err != nil {
			return err
		}
	}
	if err := k.SetDWordValue("NoModify", 1); err != nil {
		return err
	}
	if err := k.SetDWordValue("NoRepair", 1); err != nil {
		return err
	}
	start, desk := shortcuts()
	if err := makeShortcut(start, exe); err != nil {
		return err
	}
	if desktopShortcut {
		if err := makeShortcut(desk, exe); err != nil {
			return err
		}
	}
	return nil
}

func makeShortcut(path, exe string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	// Pass all paths through environment values; never interpolate user paths as
	// PowerShell source. Windows includes this COM shortcut API and PowerShell.
	script := `$ErrorActionPreference='Stop'; $w=New-Object -ComObject WScript.Shell; $s=$w.CreateShortcut($env:CONGRID_LINK); $s.TargetPath=$env:CONGRID_TARGET; $s.WorkingDirectory=[IO.Path]::GetDirectoryName($env:CONGRID_TARGET); $s.Description='Congrid Verifier'; $s.Save()`
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "CONGRID_LINK="+path, "CONGRID_TARGET="+exe)
	desktop.Hidden(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("create shortcut: %w: %s", err, out)
	}
	return nil
}

func launch() {
	cmd := exec.Command(filepath.Join(desktop.InstallDir(), "verifier-gui.exe"))
	desktop.Hidden(cmd)
	if err := cmd.Start(); err != nil {
		winui.Error(err.Error())
	}
}

func dispatchUninstall(silent bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "congrid-uninstall-*")
	if err != nil {
		return err
	}
	source, err := os.Open(exe)
	if err != nil {
		return err
	}
	defer source.Close()
	target := filepath.Join(dir, "uninstall.exe")
	f, err := os.Create(target)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, source)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	args := []string{"--remove", "--wait-pid", fmt.Sprint(os.Getpid())}
	if silent {
		args = append(args, "--silent")
	}
	cmd := exec.Command(target, args...)
	desktop.Hidden(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	// Exit this mapped image before the helper deletes the application directory.
	// The small helper remains in the user's temporary directory for OS cleanup.
	return nil
}

func uninstallApp() error {
	lock, err := desktop.Lock(desktop.DataDir())
	if err != nil {
		return fmt.Errorf("请先退出 Congrid Verifier 窗口 / Close the controller before uninstalling: %w", err)
	}
	defer windows.CloseHandle(lock)
	if err := desktop.SetAutostart("", false); err != nil {
		return err
	}
	// The parent uninstaller may still hold its image briefly on some systems.
	var removeErr error
	for i := 0; i < 20; i++ {
		removeErr = os.RemoveAll(desktop.InstallDir())
		if removeErr == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if removeErr != nil {
		return removeErr
	}
	start, desk := shortcuts()
	os.Remove(start)
	os.Remove(desk)
	if err := registry.DeleteKey(registry.CURRENT_USER, uninstallKey); err != nil && err != registry.ErrNotExist {
		return err
	}
	return nil
}
