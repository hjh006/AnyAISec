package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

type webRelease struct {
	Format int    `json:"format"`
	Schema string `json:"schema"`
	Bundle string `json:"bundle"`
}
type releaseInfo struct {
	Format     int    `json:"format"`
	Executable string `json:"executable"`
	Schema     string `json:"schema"`
	Latest     string `json:"latest"`
	Migrations int    `json:"migrations"`
	Web        string `json:"web,omitempty"`
}

func digestFile(f *os.File) ([]byte, error) {
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, errors.New("release asset must be a regular file")
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// Same stream as web/build-release.mjs. Include the index and all emitted SPA
// assets, excluding separately packaged agent downloads and operator manuals.
func webDigest(root *os.Root) (string, error) {
	names := []string{"index.html"}
	err := fs.WalkDir(root.FS(), "assets", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("unexpected release asset")
		}
		names = append(names, name)
		return nil
	})
	if err != nil || len(names) < 2 {
		return "", errors.New("release assets are missing or invalid")
	}
	slices.Sort(names)
	h := sha256.New()
	for _, name := range names {
		f, err := root.Open(filepath.FromSlash(name))
		if err != nil {
			return "", err
		}
		hash, err := digestFile(f)
		if err != nil {
			return "", err
		}
		h.Write([]byte(name + "\x00"))
		h.Write(hash)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func verifyWeb(path, schema string) (string, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return "", errors.New("release web directory unavailable")
	}
	defer root.Close()
	f, err := root.Open("release.json")
	if err != nil {
		return "", errors.New("release.json missing; rebuild the console from this release")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1025))
	var m webRelease
	if err != nil || len(b) > 1024 || jsonv2.Unmarshal(b, &m, jsonv2.RejectUnknownMembers(true)) != nil || m.Format != 1 || m.Schema != schema {
		return "", errors.New("console and service release manifests do not match")
	}
	sum, err := webDigest(root)
	if err != nil || m.Bundle != sum {
		return "", errors.New("console assets do not match the release manifest")
	}
	return sum, nil
}

func inspectRelease(web string) (releaseInfo, error) {
	var info releaseInfo
	info.Format = 1
	var err error
	info.Schema, info.Latest, info.Migrations, err = store.ReleaseSchema()
	if err != nil || info.Migrations == 0 {
		return info, errors.New("embedded migration manifest unavailable")
	}
	path, err := os.Executable()
	if err != nil {
		return info, errors.New("server binary unavailable")
	}
	f, err := os.Open(path)
	if err != nil {
		return info, errors.New("server binary unreadable")
	}
	sum, err := digestFile(f)
	if err != nil {
		return info, errors.New("server binary unreadable")
	}
	info.Executable = hex.EncodeToString(sum)
	if pin := os.Getenv("SCARLET_SERVER_SHA256"); pin != "" && pin != info.Executable {
		return info, errors.New("server binary differs from approved release")
	}
	if web != "" {
		info.Web, err = verifyWeb(web, info.Schema)
		if err != nil {
			return info, err
		}
		if pin := os.Getenv("SCARLET_WEB_SHA256"); pin != "" && pin != info.Web {
			return info, errors.New("console differs from approved release")
		}
	}
	return info, nil
}
func printReleaseInfo(web string) error {
	info, err := inspectRelease(web)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(info)
}
