package agentpoll

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
)

// Checkpoints stay at the customer. Bind them to the source credential,
// platform route and absolute path without persisting any of these values.
type resultCheckpoint struct {
	root *os.Root
	key  [32]byte
	name string
}

var errCheckpoint = errors.New("无法安全读写采集进度，请核对私有进度目录和文件，或使用 -checkpoint-dir - 仅在内存中记录")

func (s *ResultCursor) checkpoint(path, target, token string) (resultCheckpoint, error) {
	var cp resultCheckpoint
	abs, err := filepath.Abs(path)
	if err != nil || token == "" || target == "" {
		return cp, errCheckpoint
	}
	mac := hmac.New(sha256.New, []byte(token))
	fmt.Fprintf(mac, "scarlet-cursor-v1\x00%s\x00%s", target, abs)
	copy(cp.key[:], mac.Sum(nil))
	if s.CheckpointDir == "-" {
		return cp, nil
	}
	dir := s.CheckpointDir
	if dir == "" {
		dir = filepath.Dir(abs)
	}
	info, e := os.Lstat(dir)
	if e != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 || info.Mode().Perm()&0200 == 0 {
		if s.CheckpointDir != "" {
			return cp, errCheckpoint
		}
		if !s.warned {
			fmt.Fprintln(os.Stderr, "结果文件所在目录不适合保存进度，当前仅在内存记录。可用 -checkpoint-dir 指定独立的私有可写目录。")
			s.warned = true
		}
		return cp, nil
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return cp, errCheckpoint
	}
	opened, e := root.Stat(".")
	if e != nil || !os.SameFile(info, opened) || opened.Mode().Perm()&0077 != 0 {
		root.Close()
		return cp, errCheckpoint
	}
	id := sha256.Sum256(cp.key[:])
	cp.root = root
	cp.name = ".scarlet-" + hex.EncodeToString(id[:16]) + ".cursor"
	return cp, nil
}

// 16 hex offset bytes, 32 keyed prefix bytes and a 32-byte authentication
// tag. An invalid checkpoint must never cause a skip or be overwritten.
const checkpointSize = 16 + 2*sha256.Size

func (cp resultCheckpoint) tag(data []byte) []byte {
	mac := hmac.New(sha256.New, cp.key[:])
	mac.Write([]byte("position\x00"))
	mac.Write(data)
	return mac.Sum(nil)
}
func (cp resultCheckpoint) read() (int64, []byte, error) {
	st, e := cp.root.Lstat(cp.name)
	if errors.Is(e, os.ErrNotExist) {
		return 0, nil, nil
	}
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() != checkpointSize {
		return 0, nil, errCheckpoint
	}
	f, e := cp.root.Open(cp.name)
	if e != nil {
		return 0, nil, errCheckpoint
	}
	defer f.Close()
	active, e := f.Stat()
	if e != nil || !os.SameFile(st, active) || active.Mode().Perm()&0077 != 0 {
		return 0, nil, errCheckpoint
	}
	data, e := io.ReadAll(io.LimitReader(f, checkpointSize+1))
	if e != nil || len(data) != checkpointSize || !hmac.Equal(data[48:], cp.tag(data[:48])) {
		return 0, nil, errCheckpoint
	}
	n, e := strconv.ParseUint(string(data[:16]), 16, 63)
	if e != nil || n == 0 {
		return 0, nil, errCheckpoint
	}
	return int64(n), data[16:48], nil
}

// Rehash once on restart. The last line alone cannot identify a file after
// rotation, since identical trailing records can have different predecessors.
func (s *ResultCursor) restore(ctx context.Context, cp resultCheckpoint, f *os.File, info os.FileInfo, buf []byte) error {
	n, expected, err := cp.read()
	if err != nil || n == 0 || n > info.Size() {
		return err
	}
	for at := int64(0); at < n; {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		chunk := buf[:min(n-at, int64(len(buf)))]
		if _, e := f.ReadAt(chunk, at); e != nil {
			return errCheckpoint
		}
		s.prefix.Write(chunk)
		at += int64(len(chunk))
	}
	if !hmac.Equal(expected, s.prefix.Sum(nil)) {
		s.prefix.Reset()
		return nil
	}
	s.size = int(min(n, int64(len(buf))))
	s.anchor, err = tailDigest(f, n, s.size, buf)
	if err != nil || buf[s.size-1] != '\n' {
		return errCheckpoint
	}
	s.offset = n
	return nil
}

func (cp resultCheckpoint) save(s *ResultCursor) error {
	if _, _, e := cp.read(); e != nil {
		return e
	}
	data := s.prefix.Sum([]byte(fmt.Sprintf("%016x", s.offset)))
	data = append(data, cp.tag(data)...)
	var nonce [16]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		return errCheckpoint
	}
	name := ".scarlet-" + hex.EncodeToString(nonce[:]) + ".tmp"
	f, e := cp.root.OpenFile(name, os.O_EXCL|os.O_CREATE|os.O_WRONLY, 0600)
	if e != nil {
		return errCheckpoint
	}
	defer cp.root.Remove(name)
	n, e := f.Write(data)
	if e == nil && n == len(data) {
		e = f.Sync()
	}
	if f.Close() != nil || e != nil || n != len(data) || cp.root.Rename(name, cp.name) != nil {
		return errCheckpoint
	}
	return nil
}
