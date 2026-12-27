// Copyright IBM Corp. 2014, 2026
// SPDX-License-Identifier: MPL-2.0

package manager

import (
	"bytes"
	"fmt"
	"github.com/hashicorp/consul-template/config"
	dep "github.com/hashicorp/consul-template/dependency"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunner_OnceModeMultiFilePartialLoad(t *testing.T) {
	t.Run("partial_file_load_handles_nil_regex_input_until_all_loaded", func(t *testing.T) {
		tmpDir := t.TempDir()
		fileA := filepath.Join(tmpDir, "a.json")
		fileB := filepath.Join(tmpDir, "b.json")
		if err := os.WriteFile(fileA, []byte(`{"enabled": true}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fileB, []byte(`{"foo": "test123", "num": "42"}`), 0o644); err != nil {
			t.Fatal(err)
		}

		tmplContents := fmt.Sprintf(
			`{{- $a := file %q | parseJSON -}}{{- $b := file %q | parseJSON -}}{{- if $a.enabled -}}{{- if $b.foo | regexMatch "test.*" -}}matched={{ $b.foo }}{{- end -}}{{- end -}}`,
			fileA, fileB,
		)
		var out bytes.Buffer
		c := config.TestConfig(&config.Config{
			Once: true,
			Templates: &config.TemplateConfigs{
				&config.TemplateConfig{
					Contents: config.String(tmplContents),
				},
			},
		})
		r, err := NewRunner(c, true)
		if err != nil {
			t.Fatal(err)
		}
		r.outStream, r.errStream = &out, &out
		defer r.Stop()

		// Pass 1: neither file loaded.
		if err := r.Run(); err != nil {
			t.Fatalf("pass 1 failed unexpectedly: %v", err)
		}
		if len(r.dependencies) != 2 {
			t.Fatalf("expected 2 tracked dependencies, got %d", len(r.dependencies))
		}

		// Pass 2: simulate fileA loading before fileB. $a.enabled is true while
		// fileB is still missing ($b.foo is nil), which regexMatch must handle
		// cleanly as "" without aborting the runner.
		dA, err := dep.NewFileQuery(fileA)
		if err != nil {
			t.Fatal(err)
		}
		r.Receive(dA, `{"enabled": true}`)

		if err := r.Run(); err != nil {
			t.Fatalf("pass 2 with partial file load failed unexpectedly: %v", err)
		}

		// Pass 3: fileB arrives; template renders cleanly.
		dB, err := dep.NewFileQuery(fileB)
		if err != nil {
			t.Fatal(err)
		}
		r.Receive(dB, `{"foo": "test123", "num": "42"}`)

		if err := r.Run(); err != nil {
			t.Fatalf("pass 3 with all files loaded failed unexpectedly: %v", err)
		}
		if !strings.Contains(out.String(), "matched=test123") {
			t.Fatalf("expected output to contain matched=test123, got %q", out.String())
		}
	})

	t.Run("multi_file_once_mode_renders_deterministically", func(t *testing.T) {
		tmpDir := t.TempDir()
		fileA := filepath.Join(tmpDir, "a.json")
		fileB := filepath.Join(tmpDir, "b.json")
		if err := os.WriteFile(fileA, []byte(`{"enabled": true}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fileB, []byte(`{"foo": "test123", "num": "42"}`), 0o644); err != nil {
			t.Fatal(err)
		}

		tmplContents := fmt.Sprintf(
			`{{- $a := file %q | parseJSON -}}{{- $b := file %q | parseJSON -}}{{- if $a.enabled -}}{{- if $b.foo | regexMatch "test.*" -}}matched={{ $b.num | parseInt }}{{- end -}}{{- end -}}`,
			fileA, fileB,
		)

		for i := 0; i < 5; i++ {
			outFile := filepath.Join(tmpDir, fmt.Sprintf("out-%d.txt", i))
			c := config.DefaultConfig().Merge(&config.Config{
				Once: true,
				Templates: &config.TemplateConfigs{
					&config.TemplateConfig{
						Contents:    config.String(tmplContents),
						Destination: config.String(outFile),
					},
				},
			})
			c.Finalize()

			r, err := NewRunner(c, false)
			if err != nil {
				t.Fatal(err)
			}

			go r.Start()

			select {
			case err := <-r.ErrCh:
				r.Stop()
				t.Fatalf("iteration %d: unexpected runner error: %v", i, err)
			case <-r.DoneCh:
				r.Stop()
			case <-time.After(5 * time.Second):
				r.Stop()
				t.Fatalf("iteration %d: timeout waiting for runner in once mode", i)
			}

			got, err := os.ReadFile(outFile)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != "matched=42" {
				t.Fatalf("iteration %d: expected %q, got %q", i, "matched=42", string(got))
			}
		}
	})
}
