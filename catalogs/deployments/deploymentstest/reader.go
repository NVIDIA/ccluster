/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package deploymentstest

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/NVIDIA/ccluster/catalogs"
)

// Reader is a catalogs.ResourceReader over fixed objects, keyed by "Kind/name". It
// counts reads, so a test can hold a health function to the few reads it should make.
type Reader struct {
	Objects  map[string]map[string]any
	EventsOf map[string][]corev1.Event
	// Err fails every read.
	Err error

	Reads int
}

// Get returns the object stored under ref's kind and name, nil if there is none.
func (r *Reader) Get(_ context.Context, ref catalogs.ResourceRef) (*unstructured.Unstructured, error) {
	r.Reads++
	if r.Err != nil {
		return nil, r.Err
	}
	obj, ok := r.Objects[ref.Kind+"/"+ref.Name]
	if !ok {
		return nil, nil
	}
	return &unstructured.Unstructured{Object: obj}, nil
}

// Events returns the events stored under ref's kind and name.
func (r *Reader) Events(_ context.Context, ref catalogs.ResourceRef) ([]corev1.Event, error) {
	r.Reads++
	if r.Err != nil {
		return nil, r.Err
	}
	return r.EventsOf[ref.Kind+"/"+ref.Name], nil
}

// ListenerSet returns the tree node and the live object of a ListenerSet at generation 1
// with the HTTPS listener catalogs/deployments/edge renders for host. Its status is what
// istiod writes: the listener is Conflicted with reason HostnameConflict when conflicted,
// as when another ListenerSet claimed host first, and not Conflicted otherwise.
func ListenerSet(name, host string, conflicted bool) (catalogs.ObservedResource, map[string]any) {
	status, reason := "False", "NoConflicts"
	if conflicted {
		status, reason = "True", "HostnameConflict"
	}
	node := catalogs.ObservedResource{ResourceRef: catalogs.ResourceRef{
		Group: "gateway.networking.k8s.io", Version: "v1", Kind: "ListenerSet", Name: name}}
	obj := unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1", "kind": "ListenerSet",
		"spec": map[string]any{"listeners": []any{map[string]any{
			"name": "https", "hostname": host, "protocol": "HTTPS", "port": int64(443),
		}}},
		"status": map[string]any{"listeners": []any{map[string]any{
			"name": "https",
			"conditions": []any{map[string]any{
				"type": "Conflicted", "status": status, "reason": reason, "observedGeneration": int64(1),
			}},
		}}},
	}}
	obj.SetName(name)
	obj.SetGeneration(1)
	return node, obj.Object
}

// Object converts a typed object into the map a Reader holds.
func Object(t testing.TB, obj runtime.Object) map[string]any {
	t.Helper()
	out, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
