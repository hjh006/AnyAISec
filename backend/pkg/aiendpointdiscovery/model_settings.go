package aiendpointdiscovery

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/hjh006/scarlet-plume/backend/internal/dataformat"
	"github.com/pelletier/go-toml/v2"
)

type modelSetting struct {
	agent, path string
	field       []string
}

// No auth files, project overrides, environment expansion, network calls,
// includes, history, local endpoints or paths supplied by the config itself.
var modelSettings = []modelSetting{
	{"codex", ".codex/config.toml", []string{"model"}},
	{"claude", ".claude/settings.json", []string{"model"}},
	{"gemini", ".gemini/settings.json", []string{"model", "name"}},
	{"opencode", ".config/opencode/opencode.json", []string{"model"}},
	{"openclaw", ".openclaw/openclaw.json", []string{"agents", "defaults", "model"}},
	{"qwen", ".qwen/settings.json", []string{"model", "name"}},
	{"kimi", ".kimi-code/config.toml", []string{"default_model"}},
}

func validSettingsAgent(agent string) bool {
	for _, s := range modelSettings {
		if s.agent == agent {
			return true
		}
	}
	return false
}

func (a *Assets) scanSettings(home *os.Root) string {
	status := Complete
	for _, setting := range modelSettings {
		raw, err := readSetting(home, setting.path)
		// Older Kimi Code versions use a different home. Do not fall back
		// on permission, integrity or parse failures of the current file.
		if setting.agent == "kimi" && errors.Is(err, os.ErrNotExist) {
			raw, err = readSetting(home, ".kimi/config.toml")
		}
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			status = Partial
			continue
		}
		model, ok := setting.parse(raw)
		clear(raw)
		if !ok {
			status = Partial
			continue
		}
		if model != nil {
			a.Models = append(a.Models, *model)
		}
	}
	return status
}

const maxSettingBytes = 128 << 10

func readSetting(home *os.Root, path string) ([]byte, error) {
	components := strings.Split(path, "/")
	name := components[len(components)-1]
	root, err := openDirectoryPath(home, components[:len(components)-1])
	if err != nil {
		return nil, err
	}
	defer root.Close()
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() || redirectedEntry(before) || before.Size() > maxSettingBytes {
		return nil, errRedirected
	}
	file, err := root.OpenFile(name, markerOpenFlags, 0)
	if err != nil {
		return nil, errRedirected
	}
	defer file.Close()
	same := func(info os.FileInfo, err error) bool {
		return err == nil && !redirectedEntry(info) && os.SameFile(info, before) && info.Mode() == before.Mode() &&
			info.ModTime().Equal(before.ModTime()) && info.Size() == before.Size()
	}
	if !same(file.Stat()) || !singleLink(file) {
		return nil, errRedirected
	}
	raw, err := io.ReadAll(io.LimitReader(file, maxSettingBytes+1))
	if err != nil || int64(len(raw)) != before.Size() || !same(root.Lstat(name)) || !singleLink(file) || !utf8.Valid(raw) {
		clear(raw)
		return nil, errRedirected
	}
	return raw, nil
}

var modelSelector = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:+-]{0,95}(/[a-zA-Z0-9][a-zA-Z0-9_.:+-]{0,95}){0,2}$`)
var credentialSegment = regexp.MustCompile(`(?i)(^|/)(sk[-_]|hf_|gh[pousr]_|github_pat_|xox[baprs]-|AIza|AKIA|eyJ|[0-9a-f]{32,}($|/))`)

func safeSelector(value string) bool {
	if len(value) > 290 {
		return false
	}
	// Only fixed Chinese terms can supplement the ASCII model grammar.
	// Never broaden the accepted input to arbitrary text, paths or URLs.
	if hanToken.MatchString(value) {
		value = hanToken.ReplaceAllStringFunc(value, func(term string) string {
			if id := chineseModelTerms[term]; id != "" {
				return id
			}
			if providers[term] != "" {
				return "provider"
			}
			return term
		})
	}
	return modelSelector.MatchString(value) && !credentialSegment.MatchString(value) &&
		!strings.Contains(value, "..") && !strings.Contains(value, ":/")
}

func (s modelSetting) parse(raw []byte) (*Model, bool) {
	var fields map[string]any
	if strings.HasSuffix(s.path, ".toml") {
		if toml.Unmarshal(raw, &fields) != nil {
			return nil, false
		}
	} else if !dataformat.UniqueJSONKeys(json.NewDecoder(bytes.NewReader(raw))) || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, false
	}
	var value any = fields
	for _, key := range s.field {
		// Accept the legacy, single-string Qwen selector as well.
		if s.agent == "qwen" && key == "name" {
			if _, ok := value.(string); ok {
				break
			}
		}
		obj, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		value, ok = obj[key]
		if !ok {
			return nil, true
		}
	}
	if obj, ok := value.(map[string]any); ok && s.agent == "openclaw" {
		value = obj["primary"]
	}
	selector, ok := value.(string)
	if !ok || !safeSelector(selector) {
		return nil, false
	}
	var providerID string
	name := selector
	switch s.agent {
	case "opencode", "openclaw":
		if p, rest, found := strings.Cut(selector, "/"); found {
			providerID, name = p, rest
		}
	case "codex":
		if p, found := fields["model_provider"]; found {
			providerID, ok = p.(string)
			if !ok || !safeSelector(providerID) || strings.Contains(providerID, "/") {
				return nil, false
			}
		}
	case "kimi":
		// default_model is a local alias. Only the matching entry is
		// meaningful. Ignore the provider tables, keys and endpoint URLs.
		models, _ := fields["models"].(map[string]any)
		entry, _ := models[selector].(map[string]any)
		name, _ = entry["model"].(string)
		providerID, _ = entry["provider"].(string)
		if !safeSelector(name) || !safeSelector(providerID) || strings.Contains(providerID, "/") {
			return nil, false
		}
		selector = name
	}
	// A provider prefix is a configuration hint, never proof of the
	// upstream identity. Do not infer a provider from a model family.
	provider := providers[strings.ToLower(providerID)]
	if provider == "" {
		provider = unknown
	}
	if strings.Contains(name, "/") {
		name = name[strings.LastIndex(name, "/")+1:]
	}
	if s.agent == "kimi" && provider == "Moonshot" && name == "k3" {
		name = "kimi-k3"
	}
	m := classifyModel(name)
	if s.agent == "claude" {
		switch name {
		case "sonnet", "opus", "haiku", "opusplan":
			m.Family = "Claude"
		}
	}
	m.Source, m.Format, m.Agent, m.Provider = "settings", "config", s.agent, provider
	m.identify(providerID + "\x00" + selector)
	return &m, true
}
