package gitfetch

import (
	"cmp"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/object"
)

const (
	skillFileName        = "SKILL.md"
	maxScanDepth         = 3
	maxFallbackScanDepth = 5
)

var (
	standardSearchRoots = []string{
		"skills",
		"skills/.curated",
		"skills/.experimental",
		"skills/.system",
		".agents/skills",
	}

	skippedDirs = []string{
		"node_modules",
		".git",
		"dist",
		"build",
		"__pycache__",
	}
)

type discoveredSkill struct {
	folderPath string
	skillPath  string
	folderHash plumbing.Hash
	tree       *object.Tree
}

func discoverSkills(root *object.Tree, subpath string, explicitSkillPaths []string) ([]discoveredSkill, error) {
	if len(explicitSkillPaths) > 0 {
		return discoverExplicitPaths(root, explicitSkillPaths)
	}
	if subpath != "" {
		return discoverUnderSubpath(root, subpath)
	}
	return discoverDefaultRoots(root)
}

func discoverExplicitPaths(root *object.Tree, skillPaths []string) ([]discoveredSkill, error) {
	seen := make(map[string]struct{}, len(skillPaths))
	var results []discoveredSkill

	for _, sp := range skillPaths {
		folderPath := folderFromSkillPath(sp)
		if _, dup := seen[folderPath]; dup {
			continue
		}
		seen[folderPath] = struct{}{}

		t, err := treeAtPath(root, folderPath)
		if err != nil {
			if errors.Is(err, object.ErrDirectoryNotFound) || errors.Is(err, object.ErrEntryNotFound) {
				continue
			}
			return nil, fmt.Errorf("locate skill folder %q: %w", folderPath, err)
		}
		if !hasSkillFile(t) {
			continue
		}
		results = append(results, discoveredSkill{
			folderPath: folderPath,
			skillPath:  joinSkillPath(folderPath),
			folderHash: t.Hash,
			tree:       t,
		})
	}
	return results, nil
}

func discoverUnderSubpath(root *object.Tree, subpath string) ([]discoveredSkill, error) {
	cleaned := strings.Trim(path.Clean(subpath), "/")
	if cleaned == "." {
		cleaned = ""
	}
	t, err := treeAtPath(root, cleaned)
	if err != nil {
		return nil, fmt.Errorf("locate subpath %q: %w", subpath, err)
	}

	var results []discoveredSkill
	seen := make(map[string]struct{})
	if err := scanTree(t, cleaned, 0, maxScanDepth, seen, &results); err != nil {
		return nil, err
	}
	sortDiscovered(results)
	return results, nil
}

func discoverDefaultRoots(root *object.Tree) ([]discoveredSkill, error) {
	var results []discoveredSkill
	seen := make(map[string]struct{})

	if hasSkillFile(root) {
		seen[""] = struct{}{}
		results = append(results, discoveredSkill{
			folderPath: "",
			skillPath:  skillFileName,
			folderHash: root.Hash,
			tree:       root,
		})
	}

	for _, searchRoot := range standardSearchRoots {
		t, err := root.Tree(searchRoot)
		if err != nil {
			continue
		}
		if err := scanTree(t, searchRoot, 0, maxScanDepth, seen, &results); err != nil {
			return nil, err
		}
	}

	if len(results) == 0 {
		if err := scanTree(root, "", 0, maxFallbackScanDepth, seen, &results); err != nil {
			return nil, err
		}
	}

	sortDiscovered(results)
	return results, nil
}

func scanTree(t *object.Tree, prefix string, depth, maxDepth int, seen map[string]struct{}, out *[]discoveredSkill) error {
	if hasSkillFile(t) {
		if _, dup := seen[prefix]; !dup {
			seen[prefix] = struct{}{}
			*out = append(*out, discoveredSkill{
				folderPath: prefix,
				skillPath:  joinSkillPath(prefix),
				folderHash: t.Hash,
				tree:       t,
			})
		}
		return nil
	}
	if depth >= maxDepth {
		return nil
	}

	for _, entry := range t.Entries {
		if entry.Mode != filemode.Dir || slices.Contains(skippedDirs, entry.Name) {
			continue
		}
		sub, err := t.Tree(entry.Name)
		if err != nil {
			return fmt.Errorf("read subtree %q: %w", joinPath(prefix, entry.Name), err)
		}
		if err := scanTree(sub, joinPath(prefix, entry.Name), depth+1, maxDepth, seen, out); err != nil {
			return err
		}
	}
	return nil
}

func hasSkillFile(t *object.Tree) bool {
	for _, entry := range t.Entries {
		if entry.Mode == filemode.Dir {
			continue
		}
		if entry.Name == skillFileName {
			return true
		}
	}
	return false
}

func treeAtPath(root *object.Tree, folderPath string) (*object.Tree, error) {
	switch folderPath {
	case "", ".":
		return root, nil
	default:
		return root.Tree(folderPath)
	}
}

func folderFromSkillPath(skillPath string) string {
	cleaned := strings.Trim(path.Clean(skillPath), "/")
	switch cleaned {
	case skillFileName, ".":
		return ""
	}
	if trimmed, ok := strings.CutSuffix(cleaned, "/"+skillFileName); ok {
		return trimmed
	}
	return cleaned
}

func joinSkillPath(folderPath string) string {
	if folderPath == "" {
		return skillFileName
	}
	return folderPath + "/" + skillFileName
}

func joinPath(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "/" + name
}

func sortDiscovered(items []discoveredSkill) {
	slices.SortFunc(items, func(a, b discoveredSkill) int {
		return cmp.Compare(a.folderPath, b.folderPath)
	})
}

func collectBlobHashes(skills []discoveredSkill) ([]plumbing.Hash, error) {
	seen := make(map[plumbing.Hash]struct{})
	var hashes []plumbing.Hash

	for _, sk := range skills {
		if err := walkTreeBlobs(sk.tree, seen, &hashes); err != nil {
			return nil, err
		}
	}
	return hashes, nil
}

func walkTreeBlobs(t *object.Tree, seen map[plumbing.Hash]struct{}, out *[]plumbing.Hash) error {
	for _, entry := range t.Entries {
		if entry.Mode == filemode.Dir {
			sub, err := t.Tree(entry.Name)
			if err != nil {
				return fmt.Errorf("walk subtree %q: %w", entry.Name, err)
			}
			if err := walkTreeBlobs(sub, seen, out); err != nil {
				return err
			}
			continue
		}
		if entry.Mode == filemode.Submodule {
			continue
		}
		if _, ok := seen[entry.Hash]; !ok {
			seen[entry.Hash] = struct{}{}
			*out = append(*out, entry.Hash)
		}
	}
	return nil
}

// parseSkillName extracts the "name" field from SKILL.md YAML frontmatter,
// returning empty string if absent.
func parseSkillName(content []byte) string {
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return ""
	}
	frontmatter, _, ok := strings.Cut(rest, "\n---")
	if !ok {
		return ""
	}
	for line := range strings.SplitSeq(frontmatter, "\n") {
		key, val, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		if strings.TrimSpace(key) != "name" {
			continue
		}
		name := strings.TrimSpace(val)
		name = strings.Trim(name, `"'`)
		return strings.TrimSpace(name)
	}
	return ""
}
