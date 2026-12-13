package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// A successful directory GET cannot prove that its upstream extractor ran.
// An opted-in local workflow atomically publishes a Unix second or zero.
// Neither the path nor its contents are included in the platform result.
type upstreamStatus struct {
	file   string
	maxAge time.Duration
}

func (s *upstreamStatus) configure(provider string) error {
	s.file = os.Getenv("SCARLET_OM_FRESHNESS_FILE")
	age := os.Getenv("SCARLET_OM_MAX_AGE")
	if s.file == "" && age == "" {
		return nil
	}
	if provider != "openmetadata" || !filepath.IsAbs(s.file) || filepath.Clean(s.file) != s.file {
		return errors.New("请将 SCARLET_OM_FRESHNESS_FILE 设为本地 OpenMetadata 抽取状态文件的绝对路径")
	}
	s.maxAge = 5 * time.Minute
	if age != "" {
		duration, e := time.ParseDuration(age)
		if e != nil || duration < time.Minute || duration > 24*time.Hour {
			return errors.New("SCARLET_OM_MAX_AGE 须在 1 分钟至 24 小时之间")
		}
		s.maxAge = duration
	}
	return nil
}

func (s upstreamStatus) current(now time.Time) bool {
	if s.file == "" {
		return true
	}
	info, e := os.Lstat(s.file)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 21 {
		return false
	}
	f, e := os.Open(s.file)
	if e != nil {
		return false
	}
	defer f.Close()
	actual, e := f.Stat()
	if e != nil || !os.SameFile(info, actual) {
		return false
	}
	raw, e := io.ReadAll(io.LimitReader(f, 22))
	if e != nil || int64(len(raw)) != actual.Size() {
		return false
	}
	value := strings.TrimSuffix(string(raw), "\n")
	t, e := strconv.ParseInt(value, 10, 64)
	if e != nil || t <= 0 || t > now.Unix() || strconv.FormatInt(t, 10) != value {
		return false
	}
	return time.Unix(t, 0).After(now.Add(-s.maxAge))
}
