// Copyright IBM Corp. 2014, 2026
// SPDX-License-Identifier: MPL-2.0

package template

import (
	"fmt"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
)

func TestTemplate_Execute_RegexNilAndPartialMissingDeps(t *testing.T) {
	t.Run("regexMatch_nil_from_parseJSON", func(t *testing.T) {
		tpl, err := NewTemplate(&NewTemplateInput{
			Contents: `{{ if ("{}" | parseJSON).foo | regexMatch "test*" }}yes{{ else }}no{{ end }}`,
		})
		require.NoError(t, err)

		res, err := tpl.Execute(&ExecuteInput{Brain: NewBrain()})
		require.NoError(t, err)
		require.Equal(t, []byte("no"), res.Output)
	})

	t.Run("regexReplaceAll_nil_from_parseJSON", func(t *testing.T) {
		tpl, err := NewTemplate(&NewTemplateInput{
			Contents: `{{ ("{}" | parseJSON).foo | regexReplaceAll "a" "b" }}`,
		})
		require.NoError(t, err)

		res, err := tpl.Execute(&ExecuteInput{Brain: NewBrain()})
		require.NoError(t, err)
		require.Empty(t, res.Output)
	})

	t.Run("regexMatch_non_string_errors", func(t *testing.T) {
		tpl, err := NewTemplate(&NewTemplateInput{
			Contents: `{{ ("{\"foo\": 123}" | parseJSON).foo | regexMatch "123" }}`,
		})
		require.NoError(t, err)

		_, err = tpl.Execute(&ExecuteInput{Brain: NewBrain()})
		require.Error(t, err)
		require.ErrorContains(t, err, "regexMatch: expected string")
	})

	t.Run("regexReplaceAll_non_string_errors", func(t *testing.T) {
		tpl, err := NewTemplate(&NewTemplateInput{
			Contents: `{{ ("{\"foo\": 123}" | parseJSON).foo | regexReplaceAll "1" "2" }}`,
		})
		require.NoError(t, err)

		_, err = tpl.Execute(&ExecuteInput{Brain: NewBrain()})
		require.Error(t, err)
		require.ErrorContains(t, err, "regexReplaceAll: expected string")
	})

	t.Run("regexMatch_nil_empty_anchors_match_empty_string", func(t *testing.T) {
		for _, pattern := range []string{"^$", ".*"} {
			tpl, err := NewTemplate(&NewTemplateInput{
				Contents: fmt.Sprintf(`{{ if ("{}" | parseJSON).foo | regexMatch %q }}yes{{ else }}no{{ end }}`, pattern),
			})
			require.NoError(t, err)

			res, err := tpl.Execute(&ExecuteInput{Brain: NewBrain()})
			require.NoError(t, err)
			require.Equal(t, []byte("yes"), res.Output)
		}
	})

	t.Run("regexReplaceAll_nil_empty_anchor_replaces_empty_string", func(t *testing.T) {
		tpl, err := NewTemplate(&NewTemplateInput{
			Contents: `{{ ("{}" | parseJSON).foo | regexReplaceAll "^$" "default" }}`,
		})
		require.NoError(t, err)

		res, err := tpl.Execute(&ExecuteInput{Brain: NewBrain()})
		require.NoError(t, err)
		require.Equal(t, []byte("default"), res.Output)
	})

	t.Run("permanent_exec_error_not_concealed_with_missing_deps", func(t *testing.T) {
		tpl, err := NewTemplate(&NewTemplateInput{
			Contents: `{{ $n := nodes }}{{ regexMatch "[" "abc" }}`,
		})
		require.NoError(t, err)

		res, err := tpl.Execute(&ExecuteInput{Brain: NewBrain()})
		require.Error(t, err)
		require.ErrorContains(t, err, "error parsing regexp")
		require.Nil(t, res)
	})

	t.Run("denied_func_still_errors_with_missing_file_dep", func(t *testing.T) {
		tmpDir := t.TempDir()
		fileA := filepath.Join(tmpDir, "a.json")
		require.NoError(t, os.WriteFile(fileA, []byte(`{}`), 0o644))

		tpl, err := NewTemplate(&NewTemplateInput{
			Contents:         fmt.Sprintf(`{{ $a := file %q }}{{ "1" | plugin "echo" }}`, fileA),
			FunctionDenylist: []string{"plugin"},
		})
		require.NoError(t, err)

		res, err := tpl.Execute(&ExecuteInput{Brain: NewBrain()})
		require.Error(t, err)
		require.ErrorContains(t, err, "function is disabled")
		require.Nil(t, res)
	})
}
