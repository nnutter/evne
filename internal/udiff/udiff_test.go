package udiff_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/nnutter/evne/internal/udiff"
)

func TestRenderFormatsModifiedAddedDeletedAndBinaryFiles(t *testing.T) {
	t.Parallel()

	oldFiles := map[string][]byte{
		"SKILL.md":  []byte("line 1\nline 2\nline 3\n"),
		"notes.txt": []byte("keep me\n"),
		"icon.bin":  {0x00, 0x01},
	}
	newFiles := map[string][]byte{
		"SKILL.md": []byte("line 1\nchanged\nline 3\n"),
		"extra.md": []byte("new file\n"),
		"icon.bin": {0x00, 0x02},
	}

	got := udiff.Render(oldFiles, newFiles)
	assert.Contains(t, got, "--- a/SKILL.md\n+++ b/SKILL.md\n")
	assert.Contains(t, got, "-line 2\n+changed\n")
	assert.Contains(t, got, "--- /dev/null\n+++ b/extra.md\n")
	assert.Contains(t, got, "+new file\n")
	assert.Contains(t, got, "--- a/notes.txt\n+++ /dev/null\n")
	assert.Contains(t, got, "-keep me\n")
	assert.Contains(t, got, "Binary files a/icon.bin and b/icon.bin differ")

	assert.Empty(t, udiff.Render(oldFiles, oldFiles))
}

func TestSummarizeCountsFilesLinesAndBinaries(t *testing.T) {
	t.Parallel()

	oldFiles := map[string][]byte{
		"SKILL.md":  []byte("line 1\nline 2\nline 3\n"),
		"notes.txt": []byte("old note\n"),
		"icon.bin":  {0x00, 0x01, 0x02},
	}
	newFiles := map[string][]byte{
		"SKILL.md": []byte("line 1\nupdated 2\nline 3\nextra 4\n"),
		"added.md": []byte("new a\nnew b\n"),
		"icon.bin": {0x00, 0x01, 0x03},
	}

	summary := udiff.Summarize(oldFiles, newFiles)
	assert.Equal(t, 1, summary.FilesAdded)
	assert.Equal(t, 2, summary.FilesModified)
	assert.Equal(t, 1, summary.FilesDeleted)
	assert.Equal(t, 4, summary.FilesChanged())
	assert.Equal(t, 4, summary.LinesAdded)
	assert.Equal(t, 2, summary.LinesDeleted)
	assert.Equal(t, 1, summary.BinaryFiles)
	assert.Equal(t, "4 files (+4 -2, 1 binary)", summary.String())

	unchanged := udiff.Summarize(oldFiles, oldFiles)
	assert.Equal(t, 0, unchanged.FilesChanged())
	assert.Equal(t, "no changes", unchanged.String())
}
