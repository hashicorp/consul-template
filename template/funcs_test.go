// Copyright IBM Corp. 2014, 2025
// SPDX-License-Identifier: MPL-2.0

package template

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	dep "github.com/hashicorp/consul-template/dependency"
)

// NOTE: the template functions are all tested in ./template_test.go and
// the tests here are for ancillary code only.

func TestFileSandbox(t *testing.T) {
	// while most of the function can be tested lexigraphically,
	// we need to be able to walk actual symlinks.
	_, filename, _, _ := runtime.Caller(0)
	sandboxDir := filepath.Join(filepath.Dir(filename), "testdata", "sandbox")
	cases := []struct {
		name     string
		sandbox  string
		path     string
		expected error
	}{
		{
			"absolute_path_no_sandbox",
			"",
			"/path/to/file",
			nil,
		},
		{
			"relative_path_no_sandbox",
			"",
			"./path/to/file",
			nil,
		},
		{
			"absolute_path_with_sandbox",
			sandboxDir,
			filepath.Join(sandboxDir, "path/to/file"),
			nil,
		},
		{
			"relative_path_in_sandbox",
			sandboxDir,
			filepath.Join(sandboxDir, "path/to/../to/file"),
			nil,
		},
		{
			"symlink_path_in_sandbox",
			sandboxDir,
			filepath.Join(sandboxDir, "path/to/ok-symlink"),
			nil,
		},
		{
			"relative_path_escaping_sandbox",
			sandboxDir,
			filepath.Join(sandboxDir, "path/../../../funcs_test.go"),
			fmt.Errorf("'%s' is outside of sandbox",
				filepath.Join(sandboxDir, "path/../../../funcs_test.go")),
		},
		{
			"symlink_escaping_sandbox",
			sandboxDir,
			filepath.Join(sandboxDir, "path/to/bad-symlink"),
			fmt.Errorf("'%s' is outside of sandbox",
				filepath.Join(sandboxDir, "path/to/bad-symlink")),
		},
		{
			"trailing_space_in_sandbox",
			sandboxDir,
			filepath.Join(sandboxDir, "path/to/file "),
			nil,
		},
		{
			"leading_space_in_sandbox",
			sandboxDir,
			filepath.Join(sandboxDir, " path/to/file"),
			nil,
		},
	}

	for i, tc := range cases {
		t.Run(fmt.Sprintf("%d_%s", i, tc.name), func(t *testing.T) {
			// Skip test if file does not exist (for platform compatibility)
			// On macOS (APFS/HFS+ filesystems), you cannot create files with trailing spaces in their names—these filesystems automatically trim trailing spaces.
			if _, err := os.Stat(tc.path); err != nil && tc.expected == nil {
				t.Skipf("skipping %s: %v", tc.name, err)
			}
			err := pathInSandbox(tc.sandbox, tc.path)
			if err != nil && tc.expected != nil {
				if err.Error() != tc.expected.Error() {
					t.Fatalf("expected %v got %v", tc.expected, err)
				}
			} else if err != tc.expected {
				t.Fatalf("expected %v got %v", tc.expected, err)
			}
		})
	}
}

func Test_byMeta(t *testing.T) {
	svcA := &dep.HealthService{
		ServiceMeta: map[string]string{
			"version":         "v2",
			"version_num":     "2",
			"bad_version_num": "1zz",
			"env":             "dev",
		},
		ID: "svcA",
	}

	svcB := &dep.HealthService{
		ServiceMeta: map[string]string{
			"version":         "v11",
			"version_num":     "11",
			"bad_version_num": "1zz",
			"env":             "prod",
		},
		ID: "svcB",
	}

	svcC := &dep.HealthService{
		ServiceMeta: map[string]string{
			"version":         "v11",
			"version_num":     "11",
			"bad_version_num": "1zz",
			"env":             "prod",
		},
		ID: "svcC",
	}

	type args struct {
		meta     string
		services []*dep.HealthService
	}

	tests := []struct {
		name       string
		args       args
		wantGroups map[string][]*dep.HealthService
		wantErr    bool
	}{
		{
			name: "version string",
			args: args{
				meta:     "version",
				services: []*dep.HealthService{svcA, svcB, svcC},
			},
			wantGroups: map[string][]*dep.HealthService{
				"v11": {svcB, svcC},
				"v2":  {svcA},
			},
			wantErr: false,
		},
		{
			name: "version number",
			args: args{
				meta:     "version_num|int",
				services: []*dep.HealthService{svcA, svcB, svcC},
			},
			wantGroups: map[string][]*dep.HealthService{
				"00011": {svcB, svcC},
				"00002": {svcA},
			},
			wantErr: false,
		},
		{
			name: "bad version number",
			args: args{
				meta:     "bad_version_num|int",
				services: []*dep.HealthService{svcA, svcB, svcC},
			},
			wantGroups: nil,
			wantErr:    true,
		},
		{
			name: "multiple meta",
			args: args{
				meta:     "env,version_num|int,version",
				services: []*dep.HealthService{svcA, svcB, svcC},
			},
			wantGroups: map[string][]*dep.HealthService{
				"dev_00002_v2":   {svcA},
				"prod_00011_v11": {svcB, svcC},
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotGroups, err := byMeta(tt.args.meta, tt.args.services)
			if (err != nil) != tt.wantErr {
				t.Errorf("byMeta() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			onlyIDs := func(groups map[string][]*dep.HealthService) (ids map[string]map[string]int) {
				ids = make(map[string]map[string]int)
				for group, svcs := range groups {
					ids[group] = make(map[string]int)
					for _, svc := range svcs {
						ids[group][svc.ID] = 1
					}
				}
				return
			}

			gotIDs := onlyIDs(gotGroups)
			wantIDs := onlyIDs(tt.wantGroups)
			if !reflect.DeepEqual(gotGroups, tt.wantGroups) {
				t.Errorf("byMeta() = %v, want %v", gotIDs, wantIDs)
			}
		})
	}
}

func Test_byPort(t *testing.T) {
	tests := []struct {
		name         string
		services     interface{}
		wantGroupIDs map[int][]string
		wantErr      error
	}{
		{
			name: "HealthService",
			services: []*dep.HealthService{
				{Port: 8080, ID: "svcA"},
				{Port: 8080, ID: "svcB"},
				{Port: 9090, ID: "svcC"},
			},
			wantGroupIDs: map[int][]string{
				8080: {"svcA", "svcB"},
				9090: {"svcC"},
			},
			wantErr: nil,
		},
		{
			name: "CatalogService",
			services: []*dep.CatalogService{
				{ServicePort: 8080, ID: "svcA"},
				{ServicePort: 8080, ID: "svcB"},
				{ServicePort: 9090, ID: "svcC"},
			},
			wantGroupIDs: map[int][]string{
				8080: {"svcA", "svcB"},
				9090: {"svcC"},
			},
			wantErr: nil,
		},
		{
			name: "NomadService",
			services: []*dep.NomadService{
				{Port: 8080, ID: "svcA"},
				{Port: 8080, ID: "svcB"},
				{Port: 9090, ID: "svcC"},
			},
			wantGroupIDs: map[int][]string{
				8080: {"svcA", "svcB"},
				9090: {"svcC"},
			},
			wantErr: nil,
		},
		{
			name:         "empty",
			services:     []*dep.HealthService{},
			wantGroupIDs: map[int][]string{},
			wantErr:      nil,
		},
		{
			name: "unsupported type",
			services: []*dep.CatalogSnippet{
				{Name: "svcA"},
			},
			wantGroupIDs: map[int][]string{},
			wantErr:      fmt.Errorf("byPort: wrong argument type []*dependency.CatalogSnippet"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotGroups, err := byPort(tt.services)
			if tt.wantErr == nil {
				require.NoError(t, err)
			} else {
				assert.EqualError(t, err, tt.wantErr.Error())
			}

			gotGroupIDs := make(map[int][]string)
			for port, services := range gotGroups {
				for _, service := range services {
					switch tService := service.(type) {
					case *dep.HealthService:
						gotGroupIDs[port] = append(gotGroupIDs[port], tService.ID)
					case *dep.CatalogService:
						gotGroupIDs[port] = append(gotGroupIDs[port], tService.ID)
					case *dep.NomadService:
						gotGroupIDs[port] = append(gotGroupIDs[port], tService.ID)
					}
				}
			}

			if !reflect.DeepEqual(gotGroupIDs, tt.wantGroupIDs) {
				t.Errorf("byTag() = %v, want %v", gotGroupIDs, tt.wantGroupIDs)
			}
		})
	}
}

func Test_sha256Hex(t *testing.T) {
	type args struct {
		item string
	}
	tests := []struct {
		name    string
		args    args
		want    string
		wantErr bool
	}{
		{
			name: "Should return the proper string",
			args: args{
				item: "bladibla",
			},
			want:    "54cf4c66bcabb5c20e25331c01dd600b73369e97a947861bd8d3a0e0b8b3d70b",
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := sha256Hex(tt.args.item)
			if (err != nil) != tt.wantErr {
				t.Errorf("sha256Hex() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("sha256Hex() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_md5sum(t *testing.T) {
	type args struct {
		item string
	}
	tests := []struct {
		name    string
		args    args
		want    string
		wantErr bool
	}{
		{
			name: "Should return the proper string",
			args: args{
				item: "bladibla",
			},
			want:    "c6886abd136f7daece35aebb01f1b713",
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := md5sum(tt.args.item)
			if (err != nil) != tt.wantErr {
				t.Errorf("md5sum() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("md5sum() got = %v, want %v", got, tt.want)
			}
		})
	}
}

func Test_hmacSHA256Hex(t *testing.T) {
	type args struct {
		message string
		key     string
	}
	tests := []struct {
		name    string
		args    args
		want    string
		wantErr bool
	}{
		{
			name: "Should return the proper string",
			args: args{
				message: "bladibla",
				key:     "foobar",
			},
			want:    "82cd4c36fa45a1936e93d005ea2fd008350339bb9246a3ba0c8dfecb9d77155b",
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := hmacSHA256Hex(tt.args.message, tt.args.key)
			if (err != nil) != tt.wantErr {
				t.Errorf("hmacSHA256Hex() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("hmacSHA256Hex() got = %v, want %v", got, tt.want)
			}
		})
	}
}

// Test_exportedServicesFunc verifies that calling exportedServices w/ a
// different partition tracks an additional dependency
func Test_exportedServicesFunc(t *testing.T) {
	var used, missing dep.Set

	f := exportedServicesFunc(NewBrain(), &used, &missing)

	_, err := f("default")
	require.NoError(t, err)
	assert.Equal(t, "list.exportedServices(default)", used.String())
	assert.Equal(t, "list.exportedServices(default)", missing.String())

	_, err = f("ap1")
	require.NoError(t, err)
	assert.Equal(t, "list.exportedServices(default), list.exportedServices(ap1)", used.String())
	assert.Equal(t, "list.exportedServices(default), list.exportedServices(ap1)", missing.String())
}

// Test_importedServicesFunc verifies that calling importedServices w/ a
// different partition tracks an additional dependency
func Test_importedServicesFunc(t *testing.T) {
	var used, missing dep.Set

	f := importedServicesFunc(NewBrain(), &used, &missing)

	_, err := f("downstream")
	require.NoError(t, err)
	assert.Equal(t, "list.importedServices(downstream)", used.String())
	assert.Equal(t, "list.importedServices(downstream)", missing.String())

	_, err = f("ap1")
	require.NoError(t, err)
	assert.Equal(t, "list.importedServices(downstream), list.importedServices(ap1)", used.String())
	assert.Equal(t, "list.importedServices(downstream), list.importedServices(ap1)", missing.String())
}

// Test_importedServicesFunc_emptyPartition verifies that calling importedServices
// with an empty partition name returns an error
func Test_importedServicesFunc_emptyPartition(t *testing.T) {
	var used, missing dep.Set

	f := importedServicesFunc(NewBrain(), &used, &missing)

	_, err := f("")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "partition name is required")
}

func TestFileFunc_SandboxSymlinkRestoreShouldNotReuseCachedDependencyOutsideContents(t *testing.T) {
	sandboxDir := t.TempDir()
	outsideDir := t.TempDir()

	safePath := filepath.Join(sandboxDir, "safe.txt")
	require.NoError(t, os.WriteFile(safePath, []byte("safe"), 0o644))

	secretPath := filepath.Join(outsideDir, "secret.txt")
	secret := "outside-sandbox-secret"
	require.NoError(t, os.WriteFile(secretPath, []byte(secret), 0o644))

	linkPath := filepath.Join(sandboxDir, "watched.txt")
	if err := os.Symlink(safePath, linkPath); err != nil {
		t.Skipf("skipping symlink test: %v", err)
	}

	brain := NewBrain()
	used := &dep.Set{}
	missing := &dep.Set{}
	file := fileFunc(brain, used, missing, sandboxDir)

	_, err := file(linkPath)
	require.NoError(t, err)

	d := used.List()[0]

	require.NoError(t, os.Remove(linkPath))
	require.NoError(t, os.Symlink(secretPath, linkPath))

	fetched, _, err := d.Fetch(nil, nil)
	require.NoError(t, err)
	brain.Remember(d, fetched)

	require.NoError(t, os.Remove(linkPath))
	require.NoError(t, os.Symlink(safePath, linkPath))
	require.NoError(t, pathInSandbox(sandboxDir, linkPath))

	value, err := file(linkPath)
	require.NoError(t, err)
	require.NotEqual(t, secret, value)
}

func Test_regexMatch(t *testing.T) {
	tests := []struct {
		name    string
		re      string
		val     interface{}
		want    bool
		wantErr string
	}{
		{
			name: "matching_string",
			re:   "test.*",
			val:  "testing",
			want: true,
		},
		{
			name: "non_matching_string",
			re:   "test+",
			val:  "other",
			want: false,
		},
		{
			name: "empty_string_matches_empty_anchor",
			re:   "^$",
			val:  "",
			want: true,
		},
		{
			name: "nil_input_returns_false",
			re:   "test*",
			val:  nil,
			want: false,
		},
		{
			name: "nil_input_with_match_all_returns_true",
			re:   ".*",
			val:  nil,
			want: true,
		},
		{
			name: "nil_input_matches_empty_anchor",
			re:   "^$",
			val:  nil,
			want: true,
		},
		{
			name:    "invalid_regex_with_nil_returns_error",
			re:      "[",
			val:     nil,
			wantErr: "error parsing regexp",
		},
		{
			name:    "non_string_int_returns_type_error",
			re:      "123",
			val:     123,
			wantErr: "regexMatch: expected string, got int",
		},
		{
			name:    "non_string_map_returns_type_error",
			re:      ".*",
			val:     map[string]interface{}{},
			wantErr: "regexMatch: expected string, got map[string]interface {}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := regexMatch(tt.re, tt.val)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func Test_regexReplaceAll(t *testing.T) {
	tests := []struct {
		name    string
		re      string
		pl      string
		val     interface{}
		want    string
		wantErr string
	}{
		{
			name: "matching_string",
			re:   `\w`,
			pl:   "x",
			val:  "foo",
			want: "xxx",
		},
		{
			name: "nil_input_returns_empty",
			re:   `\w`,
			pl:   "x",
			val:  nil,
			want: "",
		},
		{
			name: "nil_input_with_match_all_replaces_empty_string",
			re:   ".*",
			pl:   "x",
			val:  nil,
			want: "x",
		},
		{
			name: "nil_input_with_empty_anchor_replaces_empty_string",
			re:   "^$",
			pl:   "default",
			val:  nil,
			want: "default",
		},
		{
			name:    "invalid_regex_with_nil_returns_error",
			re:      "[",
			pl:      "x",
			val:     nil,
			wantErr: "error parsing regexp",
		},
		{
			name:    "non_string_int_returns_type_error",
			re:      "1",
			pl:      "2",
			val:     123,
			wantErr: "regexReplaceAll: expected string, got int",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := regexReplaceAll(tt.re, tt.pl, tt.val)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
