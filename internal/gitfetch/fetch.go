// Package gitfetch downloads skill folders from Git repositories entirely in
// memory using go-git/v6, preferring blobless partial fetches so only the
// requested skill blobs are transferred.
package gitfetch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/go-git/go-git/v6/plumbing/protocol/capability"
	"github.com/go-git/go-git/v6/plumbing/protocol/packp"
	"github.com/go-git/go-git/v6/plumbing/transport"
	xhttp "github.com/go-git/go-git/v6/plumbing/transport/http"
	"github.com/go-git/go-git/v6/storage/memory"
)

const uploadPackCommand = "git-upload-pack"

var (
	// ErrUnauthorized indicates the remote rejected authentication (HTTP 401).
	ErrUnauthorized = errors.New("401 Unauthorized")
	// ErrForbidden indicates the remote denied access (HTTP 403).
	ErrForbidden = errors.New("403 Forbidden")
)

// FetchOptions configures which repository, revision, and skill paths to fetch.
type FetchOptions struct {
	URL        string
	Ref        string
	Commit     string
	Subpath    string
	SkillPaths []string
}

// SkillFile represents a single file inside a fetched skill directory.
type SkillFile struct {
	RelPath   string
	Mode      os.FileMode
	Content   []byte
	IsSymlink bool
}

// Skill represents a discovered skill and all of its files fetched from Git.
type Skill struct {
	Name       string
	SkillPath  string
	FolderHash string
	Commit     string
	Files      []SkillFile
}

// Fetch retrieves the discovered skills from opts.URL entirely in memory.
// When the remote supports partial-clone filters, it first fetches only commits
// and trees (blob:none) to discover skill folders, then fetches only the blobs
// inside those folders. Otherwise it falls back to a shallow 1-commit in-memory
// fetch.
func Fetch(ctx context.Context, opts FetchOptions) ([]Skill, error) {
	skills, err := fetch(ctx, opts)
	if err != nil {
		if authErr := classifyAuthError(err); authErr != nil {
			return nil, authErr
		}
		return nil, err
	}
	return skills, nil
}

func fetch(ctx context.Context, opts FetchOptions) ([]Skill, error) {
	if opts.URL == "" {
		return nil, errors.New("repository URL cannot be empty")
	}

	parsedURL, err := transport.ParseURL(opts.URL)
	if err != nil {
		return nil, fmt.Errorf("parse repository URL %q: %w", opts.URL, err)
	}

	c := newClient(parsedURL)
	defer func() { _ = c.Close() }()

	session, err := c.Handshake(ctx, &transport.Request{
		URL:     parsedURL,
		Command: uploadPackCommand,
	})
	if err != nil {
		return nil, fmt.Errorf("connect to %q: %w", opts.URL, err)
	}
	defer func() { _ = session.Close() }()

	commitHash, err := resolveCommitHash(ctx, session, opts.Ref, opts.Commit)
	if err != nil {
		return nil, err
	}

	storer, discovered, err := fetchSkillObjects(ctx, session, commitHash, opts)
	if err != nil {
		return nil, err
	}

	return materializeSkills(storer, commitHash, discovered)
}

func classifyAuthError(err error) error {
	if errors.Is(err, transport.ErrAuthenticationRequired) {
		return ErrUnauthorized
	}
	if errors.Is(err, transport.ErrAuthorizationFailed) {
		return ErrForbidden
	}
	if httpErr, ok := errors.AsType[*xhttp.Err](err); ok {
		switch httpErr.Status {
		case http.StatusUnauthorized:
			return ErrUnauthorized
		case http.StatusForbidden:
			return ErrForbidden
		}
	}
	return nil
}

func resolveCommitHash(ctx context.Context, session transport.Session, ref, commit string) (plumbing.Hash, error) {
	if commit != "" && plumbing.IsHash(commit) {
		return plumbing.NewHash(commit), nil
	}

	remoteRefs, err := session.GetRemoteRefs(ctx, nil)
	if err != nil {
		return plumbing.ZeroHash, fmt.Errorf("list remote references: %w", err)
	}

	if ref != "" {
		if h, ok := lookupRef(remoteRefs.References, ref); ok {
			return h, nil
		}
		return plumbing.ZeroHash, fmt.Errorf("remote reference %q not found", ref)
	}

	if h, ok := lookupHead(remoteRefs.References); ok {
		return h, nil
	}
	return plumbing.ZeroHash, errors.New("remote HEAD reference not found")
}

func lookupRef(refs []*plumbing.Reference, ref string) (plumbing.Hash, bool) {
	candidates := []plumbing.ReferenceName{
		plumbing.ReferenceName(ref),
		plumbing.NewBranchReferenceName(ref),
		plumbing.NewTagReferenceName(ref),
	}
	for _, want := range candidates {
		for _, r := range refs {
			if r.Name() != want {
				continue
			}
			if r.Type() == plumbing.HashReference {
				return r.Hash(), true
			}
		}
	}
	return plumbing.ZeroHash, false
}

func lookupHead(refs []*plumbing.Reference) (plumbing.Hash, bool) {
	byName := make(map[plumbing.ReferenceName]*plumbing.Reference, len(refs))
	for _, r := range refs {
		byName[r.Name()] = r
	}
	head, ok := byName[plumbing.HEAD]
	if !ok {
		return plumbing.ZeroHash, false
	}
	if head.Type() == plumbing.HashReference {
		return head.Hash(), true
	}
	target, ok := byName[head.Target()]
	if !ok {
		return plumbing.ZeroHash, false
	}
	if target.Type() == plumbing.HashReference {
		return target.Hash(), true
	}
	return plumbing.ZeroHash, false
}

func fetchSkillObjects(
	ctx context.Context,
	session transport.Session,
	commitHash plumbing.Hash,
	opts FetchOptions,
) (*memory.Storage, []discoveredSkill, error) {
	if supportsFilter(session) {
		storer, discovered, err := fetchPartial(ctx, session, commitHash, opts)
		if err == nil {
			return storer, discovered, nil
		}
	}
	return fetchShallow(ctx, session, commitHash, opts)
}

func supportsFilter(session transport.Session) bool {
	caps := session.Capabilities()
	if caps == nil {
		return false
	}
	if caps.Supports(capability.Filter) {
		return true
	}
	return slices.Contains(caps.Get("fetch"), "filter")
}

func fetchPartial(
	ctx context.Context,
	session transport.Session,
	commitHash plumbing.Hash,
	opts FetchOptions,
) (*memory.Storage, []discoveredSkill, error) {
	storer := memory.NewStorage()
	err := session.Fetch(ctx, storer, &transport.FetchRequest{
		Wants:  []plumbing.Hash{commitHash},
		Depth:  1,
		Filter: packp.FilterBlobNone(),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("blobless fetch: %w", err)
	}

	discovered, err := discoverFromCommit(storer, commitHash, opts)
	if err != nil {
		return nil, nil, err
	}
	if len(discovered) == 0 {
		return storer, nil, nil
	}

	blobHashes, err := collectBlobHashes(discovered)
	if err != nil {
		return nil, nil, err
	}
	if len(blobHashes) == 0 {
		return storer, discovered, nil
	}

	err = session.Fetch(ctx, storer, &transport.FetchRequest{
		Wants: blobHashes,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("fetch skill blobs: %w", err)
	}
	return storer, discovered, nil
}

func fetchShallow(
	ctx context.Context,
	session transport.Session,
	commitHash plumbing.Hash,
	opts FetchOptions,
) (*memory.Storage, []discoveredSkill, error) {
	storer := memory.NewStorage()
	err := session.Fetch(ctx, storer, &transport.FetchRequest{
		Wants: []plumbing.Hash{commitHash},
		Depth: 1,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("shallow fetch: %w", err)
	}

	discovered, err := discoverFromCommit(storer, commitHash, opts)
	if err != nil {
		return nil, nil, err
	}
	return storer, discovered, nil
}

func discoverFromCommit(
	storer *memory.Storage,
	commitHash plumbing.Hash,
	opts FetchOptions,
) ([]discoveredSkill, error) {
	commit, err := object.GetCommit(storer, commitHash)
	if err != nil {
		return nil, fmt.Errorf("load commit %s: %w", commitHash, err)
	}
	rootTree, err := commit.Tree()
	if err != nil {
		return nil, fmt.Errorf("load root tree for %s: %w", commitHash, err)
	}
	return discoverSkills(rootTree, opts.Subpath, opts.SkillPaths)
}

func materializeSkills(
	storer *memory.Storage,
	commitHash plumbing.Hash,
	discovered []discoveredSkill,
) ([]Skill, error) {
	skills := make([]Skill, 0, len(discovered))
	for _, d := range discovered {
		files, err := extractTreeFiles(storer, d.tree, "")
		if err != nil {
			return nil, fmt.Errorf("extract skill %q: %w", d.skillPath, err)
		}
		name := resolveSkillName(files, d.folderPath)
		skills = append(skills, Skill{
			Name:       name,
			SkillPath:  d.skillPath,
			FolderHash: d.folderHash.String(),
			Commit:     commitHash.String(),
			Files:      files,
		})
	}
	slices.SortFunc(skills, func(a, b Skill) int {
		return cmp.Compare(a.Name, b.Name)
	})
	return skills, nil
}

func extractTreeFiles(storer *memory.Storage, t *object.Tree, prefix string) ([]SkillFile, error) {
	var files []SkillFile
	for _, entry := range t.Entries {
		relPath := joinPath(prefix, entry.Name)
		if entry.Mode == filemode.Dir {
			sub, err := object.GetTree(storer, entry.Hash)
			if err != nil {
				return nil, fmt.Errorf("load subtree %q: %w", relPath, err)
			}
			subFiles, err := extractTreeFiles(storer, sub, relPath)
			if err != nil {
				return nil, err
			}
			files = append(files, subFiles...)
			continue
		}
		if entry.Mode == filemode.Submodule {
			continue
		}
		file, err := readBlobFile(storer, relPath, entry)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, nil
}

func readBlobFile(storer *memory.Storage, relPath string, entry object.TreeEntry) (SkillFile, error) {
	blob, err := object.GetBlob(storer, entry.Hash)
	if err != nil {
		return SkillFile{}, fmt.Errorf("load blob %q (%s): %w", relPath, entry.Hash, err)
	}
	r, err := blob.Reader()
	if err != nil {
		return SkillFile{}, fmt.Errorf("open blob %q: %w", relPath, err)
	}
	defer func() { _ = r.Close() }()

	content, err := io.ReadAll(r)
	if err != nil {
		return SkillFile{}, fmt.Errorf("read blob %q: %w", relPath, err)
	}

	mode := os.FileMode(0o644)
	isSymlink := entry.Mode == filemode.Symlink
	if entry.Mode == filemode.Executable {
		mode = 0o755
	}
	return SkillFile{
		RelPath:   relPath,
		Mode:      mode,
		Content:   content,
		IsSymlink: isSymlink,
	}, nil
}

func resolveSkillName(files []SkillFile, folderPath string) string {
	for _, f := range files {
		if f.RelPath == skillFileName {
			if name := parseSkillName(f.Content); name != "" {
				return name
			}
		}
	}
	if folderPath != "" {
		return path.Base(folderPath)
	}
	return strings.TrimSuffix(skillFileName, ".md")
}
