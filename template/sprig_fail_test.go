// Copyright IBM Corp. 2014, 2026
// SPDX-License-Identifier: MPL-2.0

package template

import (
	dep "github.com/hashicorp/consul-template/dependency"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestTemplate_Execute_SprigFailWithMissingDeps(t *testing.T) {
	const tmplLenCheck = `{{ if eq (len nodes) 0 }}{{ sprig_fail "ERROR" }}{{ end }}{{ range nodes }}{{ .Node }}{{ end }}`
	const tmplNotCheck = `{{ $test := nodes }}{{ if not $test }}{{ sprig_fail "Error" }}{{ end }}{{ range $test }}{{ .Node }}{{ end }}`

	t.Run("missing_deps_pass1_returns_missing_without_error", func(t *testing.T) {
		for _, contents := range []string{tmplLenCheck, tmplNotCheck} {
			tpl, err := NewTemplate(&NewTemplateInput{Contents: contents})
			require.NoError(t, err)

			res, err := tpl.Execute(&ExecuteInput{Brain: NewBrain()})
			require.NoError(t, err)
			require.NotNil(t, res)
			require.Equal(t, 1, res.Missing.Len())
			require.Equal(t, 1, res.Used.Len())
			require.Nil(t, res.Output)
		}
	})

	t.Run("empty_nodes_in_brain_returns_sprig_fail_error", func(t *testing.T) {
		b := NewBrain()
		d, err := dep.NewCatalogNodesQuery("")
		require.NoError(t, err)
		b.Remember(d, []*dep.Node{})

		tpl, err := NewTemplate(&NewTemplateInput{Contents: tmplLenCheck})
		require.NoError(t, err)

		res, err := tpl.Execute(&ExecuteInput{Brain: b})
		require.Error(t, err)
		require.ErrorContains(t, err, "ERROR")
		require.Nil(t, res)
	})

	t.Run("populated_nodes_in_brain_succeeds", func(t *testing.T) {
		b := NewBrain()
		d, err := dep.NewCatalogNodesQuery("")
		require.NoError(t, err)
		b.Remember(d, []*dep.Node{{Node: "node1"}, {Node: "node2"}})

		for _, contents := range []string{tmplLenCheck, tmplNotCheck} {
			tpl, err := NewTemplate(&NewTemplateInput{Contents: contents})
			require.NoError(t, err)

			res, err := tpl.Execute(&ExecuteInput{Brain: b})
			require.NoError(t, err)
			require.NotNil(t, res)
			require.Equal(t, 0, res.Missing.Len())
			require.Equal(t, []byte("node1node2"), res.Output)
		}
	})

	t.Run("denied_function_still_errors_immediately_with_missing_deps", func(t *testing.T) {
		cases := []struct {
			name     string
			contents string
			denylist []string
		}{
			{
				name:     "string_arg_denied_func",
				contents: `{{ $n := nodes }}{{ "1" | plugin "echo" }}`,
				denylist: []string{"plugin"},
			},
			{
				name:     "non_string_arg_denied_func",
				contents: `{{ nodes | sprig_empty }}`,
				denylist: []string{"sprig_*"},
			},
			{
				name:     "denied_sprig_fail",
				contents: `{{ $n := nodes }}{{ sprig_fail "ERROR" }}`,
				denylist: []string{"sprig_fail"},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tpl, err := NewTemplate(&NewTemplateInput{
					Contents:         tc.contents,
					FunctionDenylist: tc.denylist,
				})
				require.NoError(t, err)

				res, err := tpl.Execute(&ExecuteInput{Brain: NewBrain()})
				require.Error(t, err)
				require.ErrorContains(t, err, "function is disabled")
				require.Nil(t, res)
			})
		}
	})

	t.Run("permanent_exec_errors_not_concealed_with_missing_deps", func(t *testing.T) {
		cases := []struct {
			name     string
			contents string
			wantErr  string
		}{
			{
				name:     "invalid_regex",
				contents: `{{ $n := nodes }}{{ regexMatch "[" "abc" }}`,
				wantErr:  "error parsing regexp",
			},
			{
				name:     "invalid_parse_int",
				contents: `{{ $n := nodes }}{{ parseInt "notanumber" }}`,
				wantErr:  "invalid syntax",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tpl, err := NewTemplate(&NewTemplateInput{Contents: tc.contents})
				require.NoError(t, err)

				res, err := tpl.Execute(&ExecuteInput{Brain: NewBrain()})
				require.Error(t, err)
				require.ErrorContains(t, err, tc.wantErr)
				require.Nil(t, res)
			})
		}
	})
}
