package verifierdesktop

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func DataDir() string { return filepath.Join(os.Getenv("LOCALAPPDATA"), "Congrid", "Verifier") }
func InstallDir() string {
	return filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Congrid Verifier")
}
func MutexName(dataDir string) *uint16 {
	return windows.StringToUTF16Ptr(fmt.Sprintf("Local\\CongridVerifier-%x", sha256.Sum256([]byte(strings.ToLower(filepath.Clean(dataDir))))))
}
func Lock(dataDir string) (windows.Handle, error) {
	h, err := windows.CreateMutex(nil, false, MutexName(dataDir))
	if err != nil && h != 0 {
		windows.CloseHandle(h)
		h = 0
	}
	return h, err
}

type Controller struct {
	BinDir, DataDir string
	mu              sync.Mutex
	cmd             *exec.Cmd
	job             windows.Handle
	done            chan struct{}
	stopPath        string
	lastError       string
}

func Hidden(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

func (c *Controller) KeyAddress(key, mnemonic string) (string, error) {
	if key == "" || strings.HasPrefix(key, "-") || strings.ContainsAny(key, "\r\n\x00") {
		return "", fmt.Errorf("invalid wallet name")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	args := []string{"keys", "show", key, "--address"}
	if mnemonic != "" {
		args = []string{"keys", "add", key, "--recover", "--output", "json", "--no-backup"}
	}
	args = append(args, "--home", filepath.Join(c.DataDir, "wallet"), "--keyring-backend", "os")
	cmd := exec.CommandContext(ctx, filepath.Join(c.BinDir, "content-grid-d.exe"), args...)
	Hidden(cmd)
	if mnemonic != "" {
		cmd.Stdin = strings.NewReader(mnemonic + "\n")
	}
	// Never surface command output when a mnemonic was supplied.
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("wallet operation failed; check the wallet name, mnemonic and Windows Credential Manager (%v)", err)
	}
	address := strings.TrimSpace(string(out))
	if mnemonic != "" {
		var result struct {
			Address string `json:"address"`
		}
		if err := json.Unmarshal(out, &result); err != nil {
			return "", fmt.Errorf("invalid wallet response")
		}
		address = result.Address
	}
	if !strings.HasPrefix(address, "congrid1") || strings.ContainsAny(address, " \r\n") {
		return "", fmt.Errorf("invalid wallet address")
	}
	return address, nil
}

func (c *Controller) Running() (bool, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cmd != nil, c.lastError
}

func (c *Controller) Start() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cmd != nil {
		return nil
	}
	cfg := filepath.Join(c.DataDir, "config.json")
	s, _, err := Load(cfg)
	if err != nil {
		return err
	}
	if err = s.Validate(); err != nil {
		return err
	}
	address, err := c.KeyAddress(s.Key, "")
	if err != nil {
		return err
	}
	if address != s.Address {
		return fmt.Errorf("wallet address changed; save configuration again")
	}
	checkCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	check := exec.CommandContext(checkCtx, filepath.Join(c.BinDir, "verifierd.exe"), "--config", cfg, "--check-config")
	Hidden(check)
	if out, err := check.CombinedOutput(); err != nil {
		return fmt.Errorf("configuration: %v: %s", err, out)
	}
	listener, err := net.Listen("tcp", s.Listen)
	if err != nil {
		return fmt.Errorf("health port already in use: %w", err)
	}
	listener.Close()
	if err := os.MkdirAll(c.DataDir, 0700); err != nil {
		return err
	}
	logPath := filepath.Join(c.DataDir, "verifierd.log")
	if info, err := os.Stat(logPath); err == nil && info.Size() > 10<<20 {
		os.Remove(logPath + ".1")
		if err := os.Rename(logPath, logPath+".1"); err != nil {
			return err
		}
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	stop, err := os.CreateTemp(c.DataDir, "stop-*")
	if err != nil {
		return err
	}
	stop.Close()
	os.Remove(stop.Name())
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	// LazyProc.Call's uintptrescapes contract keeps the structure pinned during
	// the native call (including lazy DLL/procedure resolution).
	setJobInfo := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetInformationJobObject")
	if ok, _, err := setJobInfo.Call(uintptr(job), windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), unsafe.Sizeof(limits)); ok == 0 {
		windows.CloseHandle(job)
		return err
	}
	cmd := exec.Command(filepath.Join(c.BinDir, "verifierd.exe"), "--config", cfg, "--stop-file", stop.Name())
	cmd.Dir = c.DataDir
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	Hidden(cmd)
	if err := cmd.Start(); err != nil {
		windows.CloseHandle(job)
		return err
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, process)
		windows.CloseHandle(process)
	}
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		windows.CloseHandle(job)
		return fmt.Errorf("attach verifier process tree: %w", err)
	}
	done := make(chan struct{})
	c.cmd, c.job, c.done, c.stopPath, c.lastError = cmd, job, done, stop.Name(), ""
	go func() {
		err := cmd.Wait()
		c.mu.Lock()
		defer c.mu.Unlock()
		if err != nil {
			c.lastError = err.Error()
		}
		windows.CloseHandle(job)
		os.Remove(stop.Name())
		c.cmd = nil
		c.job = 0
		close(done)
	}()
	return nil
}

func (c *Controller) Stop() error {
	c.mu.Lock()
	if c.cmd == nil {
		c.mu.Unlock()
		return nil
	}
	done, job, path := c.done, c.job, c.stopPath
	if err := os.WriteFile(path, nil, 0600); err != nil {
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()
	select {
	case <-done:
		return nil
	case <-time.After(20 * time.Second):
		c.mu.Lock()
		if c.cmd != nil && c.job == job {
			windows.TerminateJobObject(job, 1)
		}
		c.mu.Unlock()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			return fmt.Errorf("verifier did not stop")
		}
		return fmt.Errorf("graceful stop timed out; process tree terminated; pending state retained")
	}
}

func (c *Controller) Status() string {
	running, lastErr := c.Running()
	if !running {
		if lastErr != "" {
			return "已停止 / Stopped\r\n" + lastErr
		}
		return "已停止 / Stopped"
	}
	s, _, err := Load(filepath.Join(c.DataDir, "config.json"))
	if err != nil {
		return err.Error()
	}
	u, err := HealthURL(s.Listen)
	if err != nil {
		return err.Error()
	}
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	resp, err := client.Get(u)
	if err != nil {
		return "进程运行中，等待健康接口 / Running, health unavailable\r\n" + err.Error()
	}
	defer resp.Body.Close()
	var h struct {
		Service         string   `json:"service"`
		Status          string   `json:"status"`
		Address         string   `json:"verifier_address"`
		Uptime          int64    `json:"uptime_seconds"`
		LastPoll        string   `json:"last_poll_success_at"`
		InFlight        int      `json:"in_flight_assignments"`
		Pending         int      `json:"pending_reveals"`
		Assignments     int      `json:"last_scan_assignments"`
		Errors          int      `json:"consecutive_errors"`
		Reasons         []string `json:"reasons"`
		DrandRound      uint64   `json:"drand_required_round"`
		DrandPending    bool     `json:"drand_pending"`
		DrandSubmitted  bool     `json:"drand_submitted"`
		AssignmentError string   `json:"last_assignment_error"`
		PendingError    string   `json:"pending_reveal_error"`
		DrandError      string   `json:"last_drand_error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 128<<10)).Decode(&h); err != nil {
		return "健康响应无效 / Invalid health response: " + err.Error()
	}
	if h.Service != "verifierd" || h.Address != s.Address {
		return "健康接口与当前 verifier 不匹配 / Health identity mismatch"
	}
	state := "运行中，尚未就绪 / Running, not ready"
	if resp.StatusCode == 200 && h.Status == "ready" {
		state = "运行正常 / Ready"
	}
	text := fmt.Sprintf("%s   |   运行时间 / Uptime: %s\r\n最近成功轮询 / Last poll: %s   |   连续错误: %d\r\n任务 / Assignments: %d   执行中: %d   待揭示 / Pending reveals: %d\r\ndrand round: %d   pending: %t   submitted: %t", state, (time.Duration(h.Uptime) * time.Second).String(), h.LastPoll, h.Errors, h.Assignments, h.InFlight, h.Pending, h.DrandRound, h.DrandPending, h.DrandSubmitted)
	for _, e := range append(h.Reasons, h.AssignmentError, h.PendingError, h.DrandError) {
		if e != "" {
			text += "\r\n" + e
		}
	}
	return text
}

func (c *Controller) LogTail() string {
	f, err := os.Open(filepath.Join(c.DataDir, "verifierd.log"))
	if err != nil {
		return "尚无日志 / No log yet"
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err.Error()
	}
	if info.Size() > 48<<10 {
		f.Seek(-(48 << 10), io.SeekEnd)
	}
	b, _ := io.ReadAll(io.LimitReader(f, 48<<10))
	return strings.ReplaceAll(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n", "\r\n")
}

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func AutostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue("CongridVerifier")
	return err == nil && v != ""
}
func SetAutostart(exe string, enable bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !enable {
		err = k.DeleteValue("CongridVerifier")
		if err == registry.ErrNotExist {
			return nil
		}
		return err
	}
	cmd := syscall.EscapeArg(exe) + " --autostart --minimized"
	if len(cmd) > 260 {
		return fmt.Errorf("autostart command exceeds Windows Run key length limit")
	}
	return k.SetStringValue("CongridVerifier", cmd)
}
