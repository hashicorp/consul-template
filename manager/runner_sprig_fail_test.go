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

func TestRunner_SprigFailWithMissingDeps(t *testing.T) {
	const tmplContents = `{{ if eq (len nodes) 0 }}{{ sprig_fail "ERROR" }}{{ end }}{{ range nodes }}{{ .Node }}{{ end }}`

	t.Run("multipass_populates_and_renders", func(t *testing.T) {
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

		// Pass 1: nodes is missing; sprig_fail must not abort the runner.
		if err := r.Run(); err != nil {
			t.Fatalf("expected pass 1 with missing deps to succeed, got: %v", err)
		}
		if len(r.dependencies) != 1 {
			t.Fatalf("expected 1 tracked dependency, got %d", len(r.dependencies))
		}

		// Pass 2: deliver populated nodes; template renders cleanly.
		d, err := dep.NewCatalogNodesQuery("")
		if err != nil {
			t.Fatal(err)
		}
		r.Receive(d, []*dep.Node{{Node: "node1"}})

		if err := r.Run(); err != nil {
			t.Fatalf("expected pass 2 with populated nodes to succeed, got: %v", err)
		}
		if !strings.Contains(out.String(), "node1") {
			t.Fatalf("expected rendered output to contain node1, got %q", out.String())
		}
	})

	t.Run("multipass_genuinely_empty_still_fails", func(t *testing.T) {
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

		// Pass 1: nodes is missing; registers dependency without failing.
		if err := r.Run(); err != nil {
			t.Fatalf("expected pass 1 with missing deps to succeed, got: %v", err)
		}

		// Pass 2: deliver empty node list; sprig_fail must now fail fatally.
		d, err := dep.NewCatalogNodesQuery("")
		if err != nil {
			t.Fatal(err)
		}
		r.Receive(d, []*dep.Node{})

		err = r.Run()
		if err == nil {
			t.Fatal("expected pass 2 with empty nodes to fail with sprig_fail error")
		}
		if !strings.Contains(err.Error(), "ERROR") {
			t.Fatalf("expected error to contain ERROR, got: %v", err)
		}
	})

	t.Run("once_mode_file_dependency_recovers_after_load", func(t *testing.T) {
		tmpDir := t.TempDir()
		srcFile := filepath.Join(tmpDir, "data.txt")
		outFile := filepath.Join(tmpDir, "out.txt")
		if err := os.WriteFile(srcFile, []byte("loaded-value"), 0o644); err != nil {
			t.Fatal(err)
		}

		tmpl := fmt.Sprintf(`{{ $v := file %q }}{{ if not $v }}{{ sprig_fail "file not loaded" }}{{ end }}{{ $v }}`, srcFile)
		c := config.DefaultConfig().Merge(&config.Config{
			Once: true,
			Templates: &config.TemplateConfigs{
				&config.TemplateConfig{
					Contents:    config.String(tmpl),
					Destination: config.String(outFile),
				},
			},
		})
		c.Finalize()

		r, err := NewRunner(c, false)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Stop()

		go r.Start()

		select {
		case err := <-r.ErrCh:
			t.Fatalf("unexpected runner error: %v", err)
		case <-r.DoneCh:
		case <-time.After(5 * time.Second):
			t.Fatal("timeout waiting for runner to finish in once mode")
		}

		got, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "loaded-value" {
			t.Fatalf("expected %q, got %q", "loaded-value", string(got))
		}
	})
}
