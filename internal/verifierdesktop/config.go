// Package verifierdesktop contains the Windows desktop's configuration and
// release format. The portable parts are tested on every development platform.
package verifierdesktop

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"content-grid-chain/internal/network"
)

type Settings struct {
	GRPC, RPC, Indexer, Listen, Key, Address string
}

func Defaults() Settings {
	return Settings{GRPC: "127.0.0.1:9090", RPC: "tcp://127.0.0.1:26657", Listen: "127.0.0.1:9200", Key: "verifier-key"}
}

func (s Settings) Validate() error {
	if _, _, err := net.SplitHostPort(s.GRPC); err != nil {
		return fmt.Errorf("gRPC must be host:port: %w", err)
	}
	u, err := url.Parse(s.RPC)
	if err != nil || u.Hostname() == "" || (u.Scheme != "tcp" && u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("RPC must be tcp://host:port, http://host:port or https://host:port")
	}
	if s.Indexer != "" {
		u, err = url.Parse(s.Indexer)
		if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Errorf("indexer must be an http(s) URL or empty")
		}
	}
	if _, err := HealthURL(s.Listen); err != nil {
		return err
	}
	if strings.TrimSpace(s.Key) == "" || strings.HasPrefix(s.Key, "-") || strings.ContainsAny(s.Key, "\r\n\x00") {
		return fmt.Errorf("invalid wallet name")
	}
	if !strings.HasPrefix(s.Address, "congrid1") || strings.ContainsAny(s.Address, " \r\n") {
		return fmt.Errorf("import or select a congrid wallet first")
	}
	return nil
}

// Only query loopback addresses, regardless of values in a manually edited file.
func HealthURL(listen string) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	n, portErr := strconv.Atoi(port)
	ip := net.ParseIP(host)
	if err != nil || portErr != nil || n < 1 || n > 65535 || ip == nil || !ip.IsLoopback() {
		return "", fmt.Errorf("health listen address must be a loopback IP and port (e.g. 127.0.0.1:9200)")
	}
	return "http://" + net.JoinHostPort(host, port) + "/readyz", nil
}

func Load(path string) (Settings, map[string]any, error) {
	s := Defaults()
	doc := map[string]any{}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return s, doc, nil
	}
	if err != nil {
		return s, nil, err
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return s, nil, err
	}
	if doc == nil {
		return s, nil, fmt.Errorf("config must be a JSON object")
	}
	read := func(m map[string]any, k string, dest *string) {
		if v, ok := m[k].(string); ok {
			*dest = v
		}
	}
	read(doc, "grpc_addr", &s.GRPC)
	read(doc, "listen_addr", &s.Listen)
	read(doc, "indexerd_base_url", &s.Indexer)
	read(doc, "verifier_address", &s.Address)
	if submit, ok := doc["submit"].(map[string]any); ok {
		read(submit, "node", &s.RPC)
		read(submit, "from", &s.Key)
	}
	return s, doc, nil
}

// Preserve advanced options when changing the fields exposed in the GUI.
func Save(path, binDir, dataDir string, s Settings) error {
	if err := s.Validate(); err != nil {
		return err
	}
	_, doc, err := Load(path)
	if err != nil {
		return err
	}
	setDefault := func(m map[string]any, k string, v any) {
		if _, ok := m[k]; !ok {
			m[k] = v
		}
	}
	doc["grpc_addr"], doc["listen_addr"] = s.GRPC, s.Listen
	doc["verifier_address"], doc["indexerd_base_url"] = s.Address, s.Indexer
	doc["state_dir"] = filepath.Join(dataDir, "state")
	setDefault(doc, "poll_interval_seconds", 15)
	setDefault(doc, "verify_scheme", "https")
	submit, _ := doc["submit"].(map[string]any)
	if submit == nil {
		submit = map[string]any{}
		doc["submit"] = submit
	}
	submit["binary"] = filepath.Join(binDir, "content-grid-d.exe")
	submit["node"], submit["from"] = s.RPC, s.Key
	submit["home"] = filepath.Join(dataDir, "wallet")
	submit["keyring_backend"], submit["keyring_passphrase_env"] = "os", ""
	setDefault(submit, "chain_id", network.DefaultChainID)
	setDefault(submit, "gas", "250000")
	if submit["fees"] == nil || submit["fees"] == "" {
		setDefault(submit, "gas_prices", "0.001ucongrid")
	}
	setDefault(submit, "broadcast_mode", "sync")
	submit["yes"] = true
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return WriteAtomic(path, append(b, '\n'))
}

func WriteAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".write-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
