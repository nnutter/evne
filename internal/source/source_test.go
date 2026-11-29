package source_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/source"
)

func TestParse(t *testing.T) {
	t.Parallel()

	type testCase struct {
		name    string
		input   string
		want    source.Spec
		wantErr string
	}

	cases := []testCase{
		{
			name:  "github shorthand",
			input: "nnutter/tillit",
			want: source.Spec{
				Source: "nnutter/tillit",
				Type:   source.TypeGitHub,
				URL:    "https://github.com/nnutter/tillit.git",
			},
		},
		{
			name:  "github shorthand with subpath",
			input: "nnutter/tillit/skills/tillit-feedback",
			want: source.Spec{
				Source:  "nnutter/tillit",
				Type:    source.TypeGitHub,
				URL:     "https://github.com/nnutter/tillit.git",
				Subpath: "skills/tillit-feedback",
			},
		},
		{
			name:  "github https url",
			input: "https://github.com/google-gemini/demolab",
			want: source.Spec{
				Source: "google-gemini/demolab",
				Type:   source.TypeGitHub,
				URL:    "https://github.com/google-gemini/demolab.git",
			},
		},
		{
			name:  "github https url with .git suffix",
			input: "https://github.com/google-gemini/demolab.git",
			want: source.Spec{
				Source: "google-gemini/demolab",
				Type:   source.TypeGitHub,
				URL:    "https://github.com/google-gemini/demolab.git",
			},
		},
		{
			name:  "github tree url with ref and subpath",
			input: "https://github.com/google-gemini/demolab/tree/main/skills/deep-research",
			want: source.Spec{
				Source:  "google-gemini/demolab",
				Type:    source.TypeGitHub,
				URL:     "https://github.com/google-gemini/demolab.git",
				Ref:     "main",
				Subpath: "skills/deep-research",
			},
		},
		{
			name:  "github tree url with ref only",
			input: "https://github.com/google-gemini/demolab/tree/v1.0.0",
			want: source.Spec{
				Source: "google-gemini/demolab",
				Type:   source.TypeGitHub,
				URL:    "https://github.com/google-gemini/demolab.git",
				Ref:    "v1.0.0",
			},
		},
		{
			name:  "github ssh scp url",
			input: "git@github.com:nnutter/tillit.git",
			want: source.Spec{
				Source: "nnutter/tillit",
				Type:   source.TypeGitHub,
				URL:    "git@github.com:nnutter/tillit.git",
			},
		},
		{
			name:  "generic git https url",
			input: "https://gitlab.example.com/team/skills.git",
			want: source.Spec{
				Source: "gitlab.example.com/team/skills",
				Type:   source.TypeGit,
				URL:    "https://gitlab.example.com/team/skills.git",
			},
		},
		{
			name:  "file url",
			input: "file:///tmp/my-repo.git",
			want: source.Spec{
				Source: "file:///tmp/my-repo",
				Type:   source.TypeGit,
				URL:    "file:///tmp/my-repo.git",
			},
		},
		{
			name:    "empty input",
			input:   "   ",
			wantErr: "empty",
		},
		{
			name:    "single segment shorthand",
			input:   "just-one-word",
			wantErr: "owner/repo",
		},
		{
			name:    "github url missing repo",
			input:   "https://github.com/google-gemini",
			wantErr: "invalid GitHub",
		},
		{
			name:    "unsupported github path",
			input:   "https://github.com/google-gemini/demolab/issues/1",
			wantErr: "unsupported GitHub",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := source.Parse(tc.input)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
