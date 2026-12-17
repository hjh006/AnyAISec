package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

type skillBaselineOptions struct {
	catalog, archive string
	request          aisecurity.ManagedSkillRequest
	aliasStdin       bool
}

var errBaselineInput = errors.New("approved Skill archive, current catalog, digest, application and exact Skill version required")

func openBaselineFile(name string, limit int64) (*os.File, error) {
	st, err := os.Lstat(name)
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > limit {
		return nil, errBaselineInput
	}
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errBaselineInput
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(st, opened) || !opened.Mode().IsRegular() || opened.Size() != st.Size() {
		f.Close()
		return nil, errBaselineInput
	}
	return f, nil
}

func writeSkillBaseline(opt skillBaselineOptions, stdin io.Reader, stdout io.Writer) error {
	runtime, alias, ok := strings.Cut(opt.request.SkillID, ":")
	if !ok || opt.catalog == "" || opt.archive == "" || opt.request.ApplicationID == "" || opt.request.CatalogDigest == "" || opt.request.Version == "" {
		return errBaselineInput
	}
	if opt.aliasStdin {
		raw, err := io.ReadAll(io.LimitReader(stdin, 67))
		if err != nil || len(raw) > 66 {
			return errors.New("invalid local installation alias")
		}
		alias = strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	}
	if !aiendpointdiscovery.ValidInstallationAlias(alias) {
		return errors.New("invalid local installation alias")
	}
	c, err := newEndpointIdentity(os.Getenv("SCARLET_ENDPOINT_KEY_HEX"), os.Getenv("SCARLET_ENDPOINT_SCOPE"), os.Getenv("SCARLET_ENDPOINT_DEVICE_ID"))
	if err != nil {
		return err
	}
	f, err := openBaselineFile(opt.archive, aisecurity.MaxArtifactArchiveBytes)
	if err != nil {
		return err
	}
	defer f.Close()
	// ReadManagedSkill loads the pinned catalog again after checking the complete archive.
	var current aisecurity.Config
	load := func(context.Context) (aisecurity.Config, error) {
		const limit = 4 << 20
		file, err := openBaselineFile(opt.catalog, limit)
		if err != nil {
			return aisecurity.Config{}, err
		}
		defer file.Close()
		raw, err := io.ReadAll(io.LimitReader(file, limit+1))
		if err != nil || len(raw) > limit {
			return aisecurity.Config{}, errBaselineInput
		}
		current, err = aisecurity.ReadManagedSkillCatalog(bytes.NewReader(raw))
		return current, err
	}
	opt.request.Member = "SKILL.md"
	marker, err := aisecurity.ReadManagedSkill(context.Background(), load, opt.request, f)
	if err != nil {
		return aisecurity.ErrManagedSkillDenied
	}
	statementRef, ok := aisecurity.SkillBaselineStatementRef(current, opt.request.SkillID, time.Now())
	if !ok {
		return aisecurity.ErrManagedSkillDenied
	}
	sum := sha256.Sum256(marker)
	skill := c.privateSkill(aiendpointdiscovery.Skill{Runtime: runtime, Name: alias, MarkerDigest: hex.EncodeToString(sum[:])})
	out := aiendpointdiscovery.SkillBaseline{DeviceRef: c.device, Runtime: runtime, SkillRef: skill.Name, ExpectedMarkerRef: skill.MarkerDigest, StatementRef: statementRef, CatalogDigest: opt.request.CatalogDigest}
	if err := out.Validate(); err != nil {
		return errBaselineInput
	}
	if json.NewEncoder(stdout).Encode(out) != nil {
		return errors.New("cannot write projected Skill baseline")
	}
	return nil
}
