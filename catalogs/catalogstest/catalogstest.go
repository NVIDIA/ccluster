/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

// Package catalogstest renders catalog charts for tests.
package catalogstest

import (
	"bytes"
	"cmp"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/yaml"

	"github.com/NVIDIA/ccluster/catalogs"
)

// ImageTag is the catalogs.ImageTagKey value Render sets, as the cp operator does on
// every chart.
const ImageTag = "ci"

// Render runs helm template on the chart directory with the chart's default values and
// ImageTag, and returns the rendered objects. It runs $HELM, or helm on PATH, as the
// Makefile does. CI must have helm; elsewhere the test is skipped without it.
func Render(t testing.TB, chart string) []unstructured.Unstructured {
	t.Helper()
	helm, err := exec.LookPath(cmp.Or(os.Getenv("HELM"), "helm"))
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("helm is required in CI: %v", err)
		}
		t.Skipf("helm not found, skipping: %v", err)
	}
	// go test caches a result by the files the test process reads, and helm reads the
	// chart in its own process. Stat every chart file so an edited template reruns.
	if err := filepath.WalkDir(chart, func(path string, _ fs.DirEntry, err error) error {
		if err == nil {
			_, err = os.Stat(path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(t.Context(), helm,
		"template", "ci", chart, "--namespace", "ccluster-ci",
		"--set-string", catalogs.ImageTagKey+"="+ImageTag).Output()
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		t.Fatalf("helm template %s: %v\n%s", chart, err, exitErr.Stderr)
	} else if err != nil {
		t.Fatalf("helm template %s: %v", chart, err)
	}

	var objects []unstructured.Unstructured
	decoder := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(out), 4096)
	for {
		var obj map[string]any
		if err := decoder.Decode(&obj); errors.Is(err, io.EOF) {
			return objects
		} else if err != nil {
			t.Fatalf("decode helm template %s: %v", chart, err)
		}
		if obj != nil { // a document of only comments
			objects = append(objects, unstructured.Unstructured{Object: obj})
		}
	}
}

// Only decodes the one object of kind in objects into into, and fails the test unless
// there is exactly one.
func Only(t testing.TB, objects []unstructured.Unstructured, kind string, into any) {
	t.Helper()
	var found []unstructured.Unstructured
	for _, obj := range objects {
		if obj.GetKind() == kind {
			found = append(found, obj)
		}
	}
	if len(found) != 1 {
		t.Fatalf("rendered %d objects of kind %s, want 1", len(found), kind)
	}
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(found[0].Object, into); err != nil {
		t.Fatalf("decode %s %s: %v", kind, found[0].GetName(), err)
	}
}
