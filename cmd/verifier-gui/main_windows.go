// Congrid Verifier is a native per-user Windows process controller. Keeping the
// daemon in the signed-in user's session makes the OS keyring usable unattended.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	desktop "content-grid-chain/internal/verifierdesktop"
	"content-grid-chain/internal/winui"
	"golang.org/x/sys/windows"
)

func main() {
	autostart := flag.Bool("autostart", false, "start verifier after loading configuration")
	minimized := flag.Bool("minimized", false, "open minimized")
	flag.Parse()
	if os.Getenv("LOCALAPPDATA") == "" {
		winui.Error("LOCALAPPDATA is unavailable")
		return
	}
	exe, err := os.Executable()
	if err != nil {
		winui.Error(err.Error())
		return
	}
	dataDir := desktop.DataDir()
	lock, err := desktop.Lock(dataDir)
	if err != nil {
		winui.Error("Congrid Verifier 已经运行，请从任务栏打开现有窗口。\nAlready running; open the existing window from the taskbar.")
		return
	}
	defer windows.CloseHandle(lock)
	c := &desktop.Controller{BinDir: filepath.Dir(exe), DataDir: dataDir}
	configPath := filepath.Join(dataDir, "config.json")
	s, _, err := desktop.Load(configPath)
	if err != nil {
		winui.Error("无法读取配置 / Cannot read config:\n" + configPath + "\n" + err.Error())
		return
	}
	w, err := winui.New("Congrid Verifier", 900, 835)
	if err != nil {
		winui.Error(err.Error())
		return
	}
	w.Label("CONGRID  /  VERIFIER", 22, 15, 800, 30)
	w.Label("配置链节点与钱包，然后保存并启动。缩小窗口可继续运行；退出窗口会停止 verifier。", 22, 47, 850, 24)
	labels := []string{"gRPC (host:port)", "RPC (tcp/http/https)", "Indexer（可选）", "健康接口 / Health", "钱包名称 / Wallet", "钱包地址 / Address"}
	values := []string{s.GRPC, s.RPC, s.Indexer, s.Listen, s.Key, s.Address}
	fields := make([]uintptr, len(labels))
	for i, label := range labels {
		y := 82 + i*33
		w.Label(label, 22, y+3, 180, 25)
		extra := uint32(0)
		if i == 5 {
			extra = 0x0800
		}
		fields[i] = w.Edit(values[i], 100+i, 205, y, 645, 26, extra)
	}
	w.Label("导入助记词 / Mnemonic", 22, 285, 180, 25)
	mnemonic := w.Edit("", 110, 205, 282, 465, 28, 0x20)
	importButton := w.Button("导入钱包 / Import", 201, 680, 281, 170, 30)
	w.Label("仅用于导入已有钱包；助记词不会写入配置或日志。请先在链上完成 verifier 注册与质押。", 22, 319, 830, 25)
	saveButton := w.Button("保存配置 / Save", 202, 22, 355, 185, 34)
	startButton := w.Button("启动 / Start", 203, 220, 355, 145, 34)
	stopButton := w.Button("停止 / Stop", 204, 378, 355, 145, 34)
	restartButton := w.Button("重启 / Restart", 205, 536, 355, 145, 34)
	refreshButton := w.Button("刷新 / Refresh", 206, 694, 355, 156, 34)
	startup := w.Control("BUTTON", "登录 Windows 后自动启动 / Start at sign-in", 207, 22, 402, 520, 26, 0x10003)
	winui.Check(startup, desktop.AutostartEnabled())
	openData := w.Button("打开数据目录", 208, 568, 399, 136, 30)
	openConfig := w.Button("高级配置 JSON", 209, 714, 399, 136, 30)
	status := w.Edit("已停止 / Stopped", 120, 22, 444, 828, 146, 0x00200844)
	w.Label("运行日志 / Log（最近 48 KB）", 22, 605, 800, 25)
	logs := w.Edit(c.LogTail(), 121, 22, 636, 828, 112, 0x00200844)
	footer := w.Label(dataDir, 22, 764, 828, 26)
	_ = footer
	busy := false
	closing := false
	var refreshing atomic.Bool
	controls := append(append([]uintptr{}, fields[:5]...), mnemonic, importButton, saveButton, startButton, stopButton, restartButton, startup, openConfig)
	read := func() desktop.Settings {
		return desktop.Settings{GRPC: strings.TrimSpace(winui.Text(fields[0])), RPC: strings.TrimSpace(winui.Text(fields[1])), Indexer: strings.TrimSpace(winui.Text(fields[2])), Listen: strings.TrimSpace(winui.Text(fields[3])), Key: strings.TrimSpace(winui.Text(fields[4])), Address: strings.TrimSpace(winui.Text(fields[5]))}
	}
	refresh := func() {
		if !refreshing.CompareAndSwap(false, true) {
			return
		}
		go func() {
			text, tail := c.Status(), c.LogTail()
			w.Post(func() {
				if !busy {
					winui.SetText(status, text)
				}
				if tail != winui.Text(logs) {
					winui.SetText(logs, tail)
					winui.ScrollEnd(logs)
				}
				if !busy {
					running, _ := c.Running()
					for _, h := range fields[:5] {
						winui.Enable(h, !running)
					}
					winui.Enable(mnemonic, !running)
					winui.Enable(importButton, !running)
					winui.Enable(saveButton, !running)
					winui.Enable(startButton, !running)
					winui.Enable(stopButton, running)
					winui.Enable(restartButton, running)
					winui.Enable(openConfig, !running)
				}
				refreshing.Store(false)
			})
		}()
	}
	work := func(label string, fn func() error, after func()) {
		if busy {
			return
		}
		busy = true
		for _, h := range controls {
			winui.Enable(h, false)
		}
		winui.SetText(status, label)
		go func() {
			err := fn()
			w.Post(func() {
				busy = false
				for _, h := range controls {
					winui.Enable(h, true)
				}
				if err != nil {
					w.Info(err.Error())
				}
				if after != nil {
					after()
				}
				refresh()
			})
		}()
	}
	save := func(settings desktop.Settings) error {
		address, err := c.KeyAddress(settings.Key, "")
		if err != nil {
			return err
		}
		settings.Address = address
		if err := desktop.Save(configPath, c.BinDir, dataDir, settings); err != nil {
			return err
		}
		w.Post(func() { winui.SetText(fields[5], address) })
		return nil
	}
	w.OnClick = func(id int) {
		if busy {
			return
		}
		switch id {
		case 201:
			settings := read()
			phrase := strings.Join(strings.Fields(winui.Text(mnemonic)), " ")
			winui.SetText(mnemonic, "")
			if phrase == "" {
				w.Info("请输入已有钱包的助记词 / Enter an existing wallet mnemonic.")
				return
			}
			work("正在导入钱包 / Importing wallet…", func() error {
				if _, err := c.KeyAddress(settings.Key, ""); err == nil {
					return fmt.Errorf("该名称已存在，请直接保存配置，或使用其他名称。\nWallet already exists; save configuration or use another name.")
				}
				address, err := c.KeyAddress(settings.Key, phrase)
				phrase = ""
				if err != nil {
					return err
				}
				w.Post(func() { winui.SetText(fields[5], address) })
				return nil
			}, nil)
		case 202:
			settings := read()
			work("保存配置 / Saving…", func() error { return save(settings) }, nil)
		case 203:
			work("启动中 / Starting…", c.Start, nil)
		case 204:
			work("正在停止，保留待揭示状态 / Stopping…", c.Stop, nil)
		case 205:
			work("重启中 / Restarting…", func() error {
				if err := c.Stop(); err != nil {
					return err
				}
				return c.Start()
			}, nil)
		case 206:
			refresh()
		case 207:
			if err := desktop.SetAutostart(exe, winui.Checked(startup)); err != nil {
				winui.Check(startup, desktop.AutostartEnabled())
				w.Info(err.Error())
			}
		case 208:
			if err := os.MkdirAll(dataDir, 0700); err == nil {
				if err := winui.Open(dataDir); err != nil {
					w.Info(err.Error())
				}
			}
		case 209:
			if err := winui.Open(configPath); err != nil {
				w.Info("请先保存配置。\nSave configuration first.\n" + err.Error())
			}
		}
	}
	_ = refreshButton
	_ = openData
	w.OnTimer = refresh
	w.OnClose = func() bool {
		if closing {
			return true
		}
		if busy {
			w.Info("操作进行中，请稍候 / An operation is in progress.")
			return false
		}
		running, _ := c.Running()
		if !running {
			return true
		}
		if !w.Confirm("退出会停止 verifier，可能错过当前任务窗口。保持运行请最小化窗口。\nExit and stop verifier? Minimize to keep it running.") {
			return false
		}
		work("停止并退出 / Stopping…", c.Stop, func() {
			running, _ := c.Running()
			if !running {
				closing = true
				w.Close()
			}
		})
		return false
	}
	refresh()
	if *autostart {
		work("自动启动 / Starting…", c.Start, nil)
	}
	w.Run(*minimized)
}
