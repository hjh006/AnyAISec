package main

import (
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/componentinventory"
	"github.com/hjh006/scarlet-plume/backend/internal/privatefile"
)

func projectComponents(input io.Reader, path, keyText string) (componentinventory.Inventory, error) {
	bad := errors.New("use a private publisher seed file and a separate component privacy key")
	var none componentinventory.Inventory
	key, e := hex.DecodeString(keyText)
	if e != nil || len(key) != 32 {
		return none, bad
	}
	defer clear(key)
	original, e := os.Lstat(path)
	if e != nil || !original.Mode().IsRegular() || !privatefile.OwnerOnly(path, original) {
		return none, bad
	}
	file, e := os.Open(path)
	if e != nil {
		return none, bad
	}
	defer file.Close()
	info, e := file.Stat()
	if e != nil || !os.SameFile(original, info) || !privatefile.OwnerOnly(path, info) || info.Size() > 66 {
		return none, bad
	}
	data, e := io.ReadAll(io.LimitReader(file, 67))
	defer clear(data)
	latest, statErr := os.Lstat(path)
	if e != nil || int64(len(data)) != info.Size() || statErr != nil || !os.SameFile(info, latest) ||
		!privatefile.OwnerOnly(path, latest) || !info.ModTime().Equal(latest.ModTime()) || info.Size() != latest.Size() {
		return none, bad
	}
	seed, e := hex.DecodeString(strings.TrimSpace(string(data)))
	if e != nil || len(seed) != 32 {
		return none, bad
	}
	defer clear(seed)
	return componentinventory.Project(input, key, seed)
}
