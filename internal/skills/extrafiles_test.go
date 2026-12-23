package skills_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/nnutter/evne/internal/gitfetch"
	"github.com/nnutter/evne/internal/skills"
)

func TestExtraFilesClassification(t *testing.T) {
	t.Parallel()

	// Regular SKILL.md only produces no extra files.
	assert.Empty(t, skills.ExtraFiles([]gitfetch.SkillFile{
		{RelPath: "SKILL.md", Mode: 0o644, Content: []byte("# Skill\n")},
	}))

	// Symlinked SKILL.md is treated as an extra file requiring approval.
	symChanges := skills.ExtraFiles([]gitfetch.SkillFile{
		{RelPath: "SKILL.md", IsSymlink: true, Content: []byte("/etc/passwd")},
	})
	assert.Equal(t, []skills.ExtraFileChange{
		{
			RelPath:       "SKILL.md",
			Kind:          skills.FileAdded,
			Size:          int64(len("/etc/passwd")),
			IsSymlink:     true,
			SymlinkTarget: "/etc/passwd",
		},
	}, symChanges)

	// Extra files are sorted and annotated with executable bit.
	got := skills.ExtraFiles([]gitfetch.SkillFile{
		{RelPath: "scripts/run.sh", Mode: 0o755, Content: []byte("#!/bin/sh\n")},
		{RelPath: "SKILL.md", Mode: 0o644, Content: []byte("# Skill\n")},
		{RelPath: "notes.md", Mode: 0o644, Content: []byte("hi")},
	})
	assert.Equal(t, []skills.ExtraFileChange{
		{RelPath: "notes.md", Kind: skills.FileAdded, Size: 2},
		{RelPath: "scripts/run.sh", Kind: skills.FileAdded, Size: 10, Executable: true},
	}, got)
}

func TestDiffExtraFilesIgnoresSkillMDOnlyChanges(t *testing.T) {
	t.Parallel()

	existing := []gitfetch.SkillFile{
		{RelPath: "SKILL.md", Mode: 0o644, Content: []byte("v1\n")},
		{RelPath: "scripts/tool.mjs", Mode: 0o644, Content: []byte("console.log(1)\n")},
	}
	next := []gitfetch.SkillFile{
		{RelPath: "SKILL.md", Mode: 0o644, Content: []byte("v2\n")},
		{RelPath: "scripts/tool.mjs", Mode: 0o644, Content: []byte("console.log(1)\n")},
	}

	assert.Empty(t, skills.DiffExtraFiles(existing, next))
}

func TestDiffExtraFilesDetectsAddedModifiedRemovedAndModeChanges(t *testing.T) {
	t.Parallel()

	existing := []gitfetch.SkillFile{
		{RelPath: "SKILL.md", Mode: 0o644, Content: []byte("v1")},
		{RelPath: "chmod.sh", Mode: 0o644, Content: []byte("#!/bin/sh\n")},
		{RelPath: "content.txt", Mode: 0o644, Content: []byte("old")},
		{RelPath: "link", IsSymlink: true, Content: []byte("a")},
		{RelPath: "removed.txt", Mode: 0o644, Content: []byte("bye")},
	}
	next := []gitfetch.SkillFile{
		{RelPath: "SKILL.md", Mode: 0o644, Content: []byte("v2")},
		{RelPath: "added.js", Mode: 0o644, Content: []byte("new")},
		{RelPath: "chmod.sh", Mode: 0o755, Content: []byte("#!/bin/sh\n")},
		{RelPath: "content.txt", Mode: 0o644, Content: []byte("new")},
		{RelPath: "link", IsSymlink: true, Content: []byte("b")},
	}

	got := skills.DiffExtraFiles(existing, next)
	assert.Equal(t, []skills.ExtraFileChange{
		{RelPath: "added.js", Kind: skills.FileAdded, Size: 3},
		{RelPath: "chmod.sh", Kind: skills.FileModified, Size: 10, Executable: true},
		{RelPath: "content.txt", Kind: skills.FileModified, Size: 3},
		{RelPath: "link", Kind: skills.FileModified, Size: 1, IsSymlink: true, SymlinkTarget: "b"},
		{RelPath: "removed.txt", Kind: skills.FileRemoved, Size: 3},
	}, got)
}
