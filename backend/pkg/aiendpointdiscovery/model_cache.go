package aiendpointdiscovery

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The depth is fixed by the repository layout, not by the local file tree.
var modelRoots = map[string][]string{
	"ollama":      {".ollama/models/manifests", ".ollama/models/manifests-v2"},
	"lmstudio":    {".lmstudio/models"},
	"huggingface": {".cache/huggingface/hub"},
	"modelscope":  {".cache/modelscope/models", ".cache/modelscope/hub/models"},
}

const maxCacheEntries = 2048
const maxCacheDirectories = 512

var shardSuffix = regexp.MustCompile(`-[0-9]{5}-of-[0-9]{5}$`)
var ollamaTag = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$`)

type cacheScan struct {
	assets         *Assets
	blobs          *os.Root
	source, status string
	entries, dirs  int
}

func (a *Assets) scanCache(home *os.Root, source string) string {
	scan := cacheScan{assets: a, source: source, status: Complete, entries: maxCacheEntries, dirs: maxCacheDirectories}
	opened := false
	for _, path := range modelRoots[source] {
		root, err := openDirectoryPath(home, strings.Split(path, "/"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			scan.status = Partial
			continue
		}
		opened = true
		if path == ".ollama/models/manifests-v2" {
			scan.blobs, _ = openDirectoryPath(home, []string{".ollama", "models", "blobs"})
		}
		scan.walk(root, nil)
		if scan.blobs != nil {
			scan.blobs.Close()
			scan.blobs = nil
		}
		root.Close()
	}
	if scan.status == Partial && !opened {
		return Unavailable
	}
	return scan.status
}

func (s *cacheScan) walk(root *os.Root, parts []string) {
	entries, limited, err := directoryEntries(root, s.entries)
	if limited || err != nil {
		s.status = Partial
	}
	s.entries -= len(entries)
	slices.SortFunc(entries, func(x, y os.DirEntry) int { return cmp.Compare(x.Name(), y.Name()) })
	if s.source == "modelscope" && len(parts) == 2 {
		s.modelScopeLegacy(root, parts, entries)
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if s.source == "huggingface" && !strings.HasPrefix(name, "models--") {
			continue
		}
		if len(s.assets.Models) >= MaxModels || s.dirs == 0 {
			s.status = Partial
			return
		}
		leaf := s.source == "ollama" && len(parts) == 3 || s.source == "lmstudio" && len(parts) == 2
		if leaf {
			s.file(root, parts, name)
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 {
			s.status = Partial
			continue
		}
		if !entry.IsDir() {
			continue
		}
		s.dirs--
		dir, err := openPlainDirectory(root, name)
		if err != nil {
			s.status = Partial
			continue
		}
		if s.source == "modelscope" && len(parts) == 0 && strings.Contains(name, "--") {
			s.modelScopeSnapshot(dir, name)
		} else if s.source == "huggingface" {
			// Cache roots can also hold tokenizers or incomplete downloads.
			// Require a snapshots directory, and never dereference its links.
			snapshots, err := openPlainDirectory(dir, "snapshots")
			if err == nil {
				list, _, readErr := directoryEntries(snapshots, 1)
				snapshots.Close()
				if readErr != nil {
					s.status = Partial
				} else if len(list) > 0 {
					pieces := strings.Split(name, "--")
					s.add(name, pieces[len(pieces)-1], "cache")
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				s.status = Partial
			}
		} else if s.entries > 0 {
			s.walk(dir, append(parts, name))
		} else {
			s.status = Partial
		}
		dir.Close()
	}
}

// ModelScope Hub stores owner--repo/snapshots/revision. Only look for
// ordinary revision directories. Never follow links to model blobs.
func (s *cacheScan) modelScopeSnapshot(root *os.Root, name string) {
	owner, repo, _ := strings.Cut(name, "--")
	if owner == "" || repo == "" {
		return
	}
	if s.dirs == 0 {
		s.status = Partial
		return
	}
	s.dirs--
	dir, err := openPlainDirectory(root, "snapshots")
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		s.status = Partial
		return
	}
	defer dir.Close()
	revisions, limited, err := directoryEntries(dir, s.entries)
	s.entries -= len(revisions)
	if limited || err != nil {
		s.status = Partial
	}
	for _, rev := range revisions {
		if strings.HasPrefix(rev.Name(), ".") {
			continue
		}
		info, err := dir.Lstat(rev.Name())
		if err != nil || redirectedEntry(info) {
			s.status = Partial
		} else if info.IsDir() {
			s.add(name, repo, "cache")
			return
		}
	}
}

// Older SDKs escaped dots in owner/repo directories as "___". Avoid
// counting empty folders, lock files and individual weight shards as models.
func (s *cacheScan) modelScopeLegacy(root *os.Root, parts []string, entries []os.DirEntry) {
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		if strings.HasPrefix(name, ".") || !(name == "configuration.json" || name == "config.json" ||
			strings.HasSuffix(name, ".safetensors") || strings.HasSuffix(name, ".gguf") ||
			name == "pytorch_model.bin") {
			continue
		}
		info, err := root.Lstat(entry.Name())
		if err != nil || redirectedEntry(info) || !info.Mode().IsRegular() || info.Size() == 0 {
			s.status = Partial
			continue
		}
		s.add(strings.Join(parts, "/"), strings.ReplaceAll(parts[1], "___", "."), "cache")
		return
	}
}

func (s *cacheScan) file(root *os.Root, parts []string, name string) {
	lower := strings.ToLower(name)
	var format string
	switch {
	case s.source == "ollama" && ollamaTag.MatchString(name):
		format = "manifest"
	case s.source == "lmstudio" && strings.HasSuffix(lower, ".gguf") && !strings.HasPrefix(lower, "mmproj"):
		format = "gguf"
	case s.source == "lmstudio" && strings.HasSuffix(lower, ".safetensors"):
		format = "safetensors"
	default:
		return
	}
	info, err := root.Lstat(name)
	if err == nil && s.blobs != nil && info.Mode()&os.ModeSymlink != 0 {
		// Ollama v2 uses a relative reference on Unix. Inspect the link
		// text without resolving it. Only a validated digest basename
		// may be looked up in the independently opened blobs directory.
		target, e := root.Readlink(name)
		digest, ok := strings.CutPrefix(filepath.ToSlash(target), "../../../../blobs/sha256-")
		if e != nil || !ok || !baselineDigest.MatchString(digest) {
			s.status = Partial
			return
		}
		info, err = s.blobs.Lstat("sha256-" + digest)
	}
	if err != nil || redirectedEntry(info) || !info.Mode().IsRegular() || info.Size() == 0 {
		s.status = Partial
		return
	}
	// Count split weights once. The private identity still distinguishes
	// different publishers, registries, variants and tags on this device.
	if format != "manifest" {
		stem := name[:len(name)-len(format)-1]
		name = shardSuffix.ReplaceAllString(stem, "") + "." + format
	} else {
		parts = slices.Clone(parts)
		parts[0] = strings.ReplaceAll(parts[0], "%3A", ":")
		if parts[0] == "registry.ollama.ai" {
			parts[0] = "ollama.com"
		}
	}
	s.add(strings.Join(parts, "/")+"/"+name, parts[len(parts)-1]+"-"+name, format)
}

func (s *cacheScan) add(id, hint, format string) {
	m := classifyModel(hint)
	m.Source, m.Format = s.source, format
	m.identify(id)
	for _, prior := range s.assets.Models {
		if prior.localDigest == m.localDigest {
			return
		}
	}
	s.assets.Models = append(s.assets.Models, m)
}
