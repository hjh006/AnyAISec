package aisecurity

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"time"
	"unicode/utf8"
)

type ManagedSkillRequest struct {
	ApplicationID string
	SkillID       string
	Version       string
	CatalogDigest string
	Member        string
}

var ErrManagedSkillDenied = errors.New("managed skill denied: current trust or package evidence did not match")

// ReadManagedSkillCatalog applies the runtime JSON boundary to an exported catalog.
func ReadManagedSkillCatalog(source io.Reader) (Config, error) {
	var catalog Config
	if source == nil || strictJSON(source, &catalog) != nil {
		return Config{}, ErrManagedSkillDenied
	}
	return catalog, nil
}

// ReadManagedSkill reads one regular member from a bounded immutable ZIP
// snapshot. The managed caller supplies the application and a loader for the
// currently trusted, published catalog. Use the returned bytes directly instead
// of opening the original source again after the check.
func ReadManagedSkill(ctx context.Context, catalog func(context.Context) (Config, error), request ManagedSkillRequest, source io.Reader) ([]byte, error) {
	if request.Member == "" {
		request.Member = skillMarker
	}
	if ctx.Err() != nil || catalog == nil || !validID(request.ApplicationID) || !artifactSkillID(request.SkillID) ||
		!validID(request.Version) || !digest.MatchString(request.CatalogDigest) || !artifactFileName(request.Member) {
		return nil, ErrManagedSkillDenied
	}
	statement, ok := currentManagedSkill(ctx, catalog, request)
	if !ok {
		return nil, ErrManagedSkillDenied
	}
	raw, err := readArtifactArchive(source)
	if err != nil || artifactDataSHA256(raw) != statement.SkillPackage.ArchiveSHA256 {
		return nil, ErrManagedSkillDenied
	}
	artifact, contents, err := inspectArtifactArchive(raw, request.Member)
	marker := contents[skillMarker]
	data, present := contents[request.Member]
	if err != nil || artifact.ManifestSHA256 != statement.SkillPackage.ManifestSHA256 || !present ||
		len(bytes.TrimSpace(marker)) == 0 || !utf8.Valid(marker) || artifactDataSHA256(marker) != statement.Digest {
		return nil, ErrManagedSkillDenied
	}
	if _, ok := currentManagedSkill(ctx, catalog, request); !ok {
		return nil, ErrManagedSkillDenied
	}
	return data, nil
}

func currentManagedSkill(ctx context.Context, catalog func(context.Context) (Config, error), request ManagedSkillRequest) (ArtifactStatement, bool) {
	if ctx.Err() != nil {
		return ArtifactStatement{}, false
	}
	cfg, err := catalog(ctx)
	if err != nil || ctx.Err() != nil || ConfigDigest(cfg) != request.CatalogDigest {
		return ArtifactStatement{}, false
	}
	statement, _, ok := trustedSkillStatement(cfg, request.SkillID, request.ApplicationID, time.Now())
	return statement, ok && statement.Version == request.Version
}

// SkillBaselineStatementRef identifies a trusted, unexpired signed Skill package
// bound to an enabled application. The reference commits to its verified signature
// and publisher key. The enclosing baseline separately pins the published catalog.
func SkillBaselineStatementRef(cfg Config, assetID string, now time.Time) (string, bool) {
	statement, key, ok := trustedSkillStatement(cfg, assetID, "", now)
	if !ok {
		return "", false
	}
	return skillStatementReference(statement, key), true
}

// SkillBaselineStatementRefs builds the current catalog lookup with a single
// configuration validation and at most one signature check per Skill.
func SkillBaselineStatementRefs(cfg Config, now time.Time) map[string]string {
	refs := make(map[string]string)
	policy := cfg.Policy.ArtifactProvenance
	if policy == nil || now.IsZero() || ValidateConfig(cfg) != nil {
		return refs
	}
	for _, statement := range policy.Statements {
		if key := currentSkillSigner(cfg, statement, "", now); key != "" {
			refs[statement.AssetID] = skillStatementReference(statement, key)
		}
	}
	return refs
}

func skillStatementReference(statement ArtifactStatement, key string) string {
	return hash([]string{"scarlet-endpoint-skill-statement-v1", key, statement.Signature})
}

func trustedSkillStatement(cfg Config, assetID, applicationID string, now time.Time) (ArtifactStatement, string, bool) {
	policy := cfg.Policy.ArtifactProvenance
	if policy == nil || now.IsZero() || ValidateConfig(cfg) != nil {
		return ArtifactStatement{}, "", false
	}
	for _, statement := range policy.Statements {
		if statement.Kind == "skill" && statement.AssetID == assetID {
			key := currentSkillSigner(cfg, statement, applicationID, now)
			return statement, key, key != ""
		}
	}
	return ArtifactStatement{}, "", false
}

// Callers have validated the catalog. Signing trust and active application
// bindings are always checked together, including for the aggregate lookup.
func currentSkillSigner(cfg Config, statement ArtifactStatement, applicationID string, now time.Time) string {
	if statement.Kind != "skill" || statement.SkillPackage == nil || !now.Before(statement.SkillPackage.ExpiresAt) {
		return ""
	}
	policy := cfg.Policy.ArtifactProvenance
	allowed := policy.SkillApplications[statement.AssetID]
	if !slices.ContainsFunc(cfg.Applications, func(app Application) bool {
		return app.Enabled && (applicationID == "" || app.ID == applicationID) && slices.Contains(allowed, app.ID)
	}) {
		return ""
	}
	for _, publisher := range policy.Publishers {
		if publisher.ID == statement.PublisherID && verifyArtifactStatement(artifactPublicKey(publisher.PublicKey), statement) {
			return publisher.PublicKey
		}
	}
	return ""
}
