package agentpoll

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"hash"
	"io"
	"os"
)

func PrivateFile(path string) (*os.File, os.FileInfo, error) {
	denied := errors.New("请使用仅属主可读的普通文件，不能使用符号链接")
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 {
		return nil, nil, denied
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, denied
	}
	active, err := f.Stat()
	if err != nil || !os.SameFile(st, active) || !active.Mode().IsRegular() || active.Mode().Perm()&0077 != 0 {
		f.Close()
		return nil, nil, denied
	}
	return f, active, nil
}

// Never advance past a partial or unacknowledged line. An empty
// CheckpointDir uses a private input directory, "-" means memory only.
type ResultCursor struct {
	CheckpointDir string
	warned        bool
	resultPosition
}
type resultPosition struct {
	key    [32]byte
	prefix hash.Hash
	dirty  bool
	file   os.FileInfo
	offset int64
	anchor [32]byte
	size   int
}

func tailDigest(f *os.File, offset int64, n int, buf []byte) ([32]byte, error) {
	_, err := f.ReadAt(buf[:n], offset-int64(n))
	return sha256.Sum256(buf[:n]), err
}

func (s *ResultCursor) Offset() int64 { return s.offset }

// Poll reads bounded, newline-terminated results only after the caller has
// checked its source binding. Delivery errors leave this record pending.
func (s *ResultCursor) Poll(ctx context.Context, path, target, token string, deliver func([]byte) error) (err error) {
	f, info, err := PrivateFile(path)
	if err != nil {
		return err
	}
	defer f.Close()
	cp, e := s.checkpoint(path, target, token)
	if e != nil {
		return e
	}
	if cp.root != nil {
		defer cp.root.Close()
	}
	var verify [64 << 10]byte
	reset := func() {
		s.resultPosition = resultPosition{file: info, key: cp.key, prefix: hmac.New(sha256.New, cp.tag([]byte("content")))}
	}
	// A same-length rewrite can keep the final line identical. Verify the
	// complete prefix on replacement or modification without growth.
	if s.file == nil || !os.SameFile(s.file, info) || s.key != cp.key ||
		info.Size() <= s.file.Size() && !s.file.ModTime().Equal(info.ModTime()) {
		reset()
		if cp.root != nil {
			if e = s.restore(ctx, cp, f, info, verify[:]); e != nil {
				s.resultPosition = resultPosition{}
				return e
			}
		}
	} else if s.offset > info.Size() {
		reset()
	}
	s.file = info
	if s.offset > 0 {
		anchor, e := tailDigest(f, s.offset, s.size, verify[:])
		if e != nil {
			return errors.New("无法核对结果文件")
		}
		if anchor != s.anchor {
			reset()
		}
	}
	if cp.root != nil {
		// Flush the confirmed prefix even when a later record was rejected.
		flush := func() error {
			if !s.dirty {
				return nil
			}
			if e := cp.save(s); e != nil {
				return e
			}
			s.dirty = false
			return nil
		}
		if e := flush(); e != nil {
			return e
		}
		defer func() {
			if e := flush(); e != nil {
				err = errors.Join(err, e)
			}
		}()
	}
	r := bufio.NewReaderSize(io.NewSectionReader(f, s.offset, info.Size()-s.offset), 64<<10)
	for i := 0; i < 200; i++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line, e := r.ReadSlice('\n')
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return errors.New("结果行超过 64 KiB 或未能读取")
		}
		// An acknowledgement belongs to this record, even if the log
		// is truncated and rewritten while the request is in flight.
		digest := sha256.Sum256(line)
		if len(bytes.TrimSpace(line)) > 0 {
			if e = deliver(line); e != nil {
				return e
			}
		}
		next := s.offset + int64(len(line))
		anchor, e := tailDigest(f, next, len(line), verify[:])
		if e != nil || anchor != digest {
			s.resultPosition = resultPosition{}
			return errors.New("结果文件已变化，请检查采集端")
		}
		s.prefix.Write(verify[:len(line)])
		s.dirty = true
		s.offset, s.anchor, s.size = next, anchor, len(line)
	}
	return nil
}
