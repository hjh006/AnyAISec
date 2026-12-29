package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aidrsignal"
	"github.com/hjh006/scarlet-plume/backend/internal/privatefile"
)

var nativeOrigin = regexp.MustCompile(`^chrome-extension://[a-p]{32}/$`)
var errConfig = errors.New("请核对本机消息配置及私有文件权限")

type hostConfig struct {
	URL       string `json:"url"`
	Token     string `json:"token"`
	DeviceRef string `json:"deviceRef"`
	Extension string `json:"extensionId"`
}

func manifest(id string, out io.Writer) error {
	origin := "chrome-extension://" + id + "/"
	path, e := os.Executable()
	if e != nil || !filepath.IsAbs(path) || !nativeOrigin.MatchString(origin) {
		return invalid
	}
	return json.NewEncoder(out).Encode(map[string]any{
		"name": "com.anyaisec.aidr", "description": "AIDR managed form observations",
		"path": path, "type": "stdio", "allowed_origins": []string{origin},
	})
}

func hostFile() (string, error) {
	dir, e := os.UserConfigDir()
	if e != nil || !filepath.IsAbs(dir) {
		return "", errConfig
	}
	return filepath.Join(dir, "AIDR", "native.json"), nil
}

// Never place a platform credential or device key in the extension.
func enrollBrowser(origin, id string) error {
	if !nativeOrigin.MatchString("chrome-extension://" + id + "/") {
		return invalid
	}
	cfg := hostConfig{URL: origin, Token: os.Getenv("SCARLET_AIDR_TOKEN"), DeviceRef: os.Getenv("SCARLET_AIDR_DEVICE_REF"), Extension: id}
	if _, e := newSender(origin, cfg.Token, false); e != nil || !validDevice(cfg.DeviceRef) {
		return invalid
	}
	path, e := hostFile()
	if e != nil || os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return errConfig
	}
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return errConfig
	}
	if !validHostFile(path, f) || json.NewEncoder(f).Encode(cfg) != nil || f.Sync() != nil {
		f.Close()
		os.Remove(path)
		return errConfig
	}
	return f.Close()
}

func validHostFile(path string, f *os.File) bool {
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || !privatefile.OwnerOnly(path, info) {
		return false
	}
	current, e := os.Lstat(path)
	return e == nil && current.Mode().IsRegular() && os.SameFile(info, current)
}

func readHostConfig(path, origin string) (hostConfig, error) {
	var empty, cfg hostConfig
	pre, e := os.Lstat(path)
	if e != nil || !pre.Mode().IsRegular() || pre.Size() > 4096 {
		return empty, errConfig
	}
	f, e := os.Open(path)
	if e != nil {
		return empty, errConfig
	}
	defer f.Close()
	if !validHostFile(path, f) {
		return empty, errConfig
	}
	data, e := io.ReadAll(io.LimitReader(f, 4097))
	if e != nil || len(data) > 4096 || !decodeJSON(data, &cfg, true) || !nativeOrigin.MatchString(origin) ||
		origin != "chrome-extension://"+cfg.Extension+"/" || !validDevice(cfg.DeviceRef) {
		return empty, errConfig
	}
	return cfg, nil
}

func nativeHost(origin string) bool {
	path, e := hostFile()
	if e != nil {
		return false
	}
	cfg, e := readHostConfig(path, origin)
	if e != nil {
		return false
	}
	out, e := newSender(cfg.URL, cfg.Token, false)
	if e != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ok := out.native(ctx, cfg.DeviceRef, os.Stdin) == nil
	b, _ := json.Marshal(map[string]bool{"confirmed": ok})
	if binary.Write(os.Stdout, binary.NativeEndian, uint32(len(b))) != nil {
		return false
	}
	_, e = os.Stdout.Write(b)
	return e == nil
}

// One sendNativeMessage frame per invocation, with a closed event vocabulary.
// The browser cannot choose a device, destination, product, timestamp or risk.
func (s sender) native(ctx context.Context, device string, in io.Reader) error {
	var size uint32
	if binary.Read(in, binary.NativeEndian, &size) != nil || size == 0 || size > 128 {
		return invalid
	}
	b := make([]byte, size)
	if _, e := io.ReadFull(in, b); e != nil {
		return invalid
	}
	var event struct {
		Kind string `json:"kind"`
	}
	if !decodeJSON(b, &event, true) {
		return invalid
	}
	r := aidrsignal.Report{Source: "browser", Product: "managed_form", EntityRef: device, Kind: event.Kind, Severity: "P3", ObservedAt: time.Now().UTC(), EventRef: randomRef(32)}
	if event.Kind == "policy_block" {
		r.Severity = "P2"
	}
	return s.send(ctx, r)
}
