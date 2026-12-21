/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package kubeprometheusstack

import (
	"context"
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	"github.com/NVIDIA/ccluster/catalogs"
)

// reader is a catalogs.ResourceReader over fixed objects, keyed by "Kind/name". It counts
// reads, so a test can hold Health to the reads it should make.
type reader struct {
	objects map[string]map[string]any
	err     error
	reads   int
}

func (r *reader) Get(_ context.Context, ref catalogs.ResourceRef) (*unstructured.Unstructured, error) {
	r.reads++
	if r.err != nil {
		return nil, r.err
	}
	obj, ok := r.objects[ref.Kind+"/"+ref.Name]
	if !ok {
		return nil, nil
	}
	return &unstructured.Unstructured{Object: obj}, nil
}

func (r *reader) Events(context.Context, catalogs.ResourceRef) ([]corev1.Event, error) {
	return nil, nil
}

// The health Argo CD reports for a resource, as catalogs.ObservedResource.Health holds it.
const (
	healthy     = string(v1alpha1.ComponentHealthHealthy)
	progressing = string(v1alpha1.ComponentHealthProgressing)
	degraded    = string(v1alpha1.ComponentHealthDegraded)
)

const (
	alertmanagerKey = "Alertmanager/prometheus-op-kube-prometh-alertmanager"

	// reconciledGeneration is the generation every condition below was written for.
	reconciledGeneration = 2

	waitingMessage = "waiting for prometheus-operator"

	// crashLoopBackOff is kubectl's STATUS for a Pod that crash-loops, as the tree holds it.
	crashLoopBackOff = "CrashLoopBackOff"
)

// condition is one prometheus-operator condition for reconciledGeneration, as the
// Alertmanager's JSON holds it.
func condition(conditionType, status, reason, message string) map[string]any {
	return map[string]any{
		"type": conditionType, "status": status, "reason": reason, "message": message,
		"observedGeneration": int64(reconciledGeneration),
	}
}

// alertmanagerAt is an Alertmanager at generation with the given conditions, or no status
// at all when there are none.
func alertmanagerAt(generation int64, conditions ...map[string]any) map[string]any {
	obj := map[string]any{
		"apiVersion": "monitoring.coreos.com/v1", "kind": "Alertmanager",
		"metadata": map[string]any{"name": "prometheus-op-kube-prometh-alertmanager", "generation": generation},
	}
	if len(conditions) > 0 {
		list := make([]any, 0, len(conditions))
		for _, c := range conditions {
			list = append(list, c)
		}
		obj["status"] = map[string]any{"conditions": list}
	}
	return obj
}

func TestHealth(t *testing.T) {
	alertmanager := catalogs.ObservedResource{ResourceRef: catalogs.ResourceRef{
		Group: "monitoring.coreos.com", Version: "v1", Kind: "Alertmanager",
		Namespace: PrometheusNamespace, Name: "prometheus-op-kube-prometh-alertmanager", UID: "a1"}}
	prometheus := catalogs.ObservedResource{
		ResourceRef: catalogs.ResourceRef{Group: "monitoring.coreos.com", Version: "v1", Kind: "Prometheus",
			Namespace: PrometheusNamespace, Name: "prometheus-op-kube-prometh-prometheus", UID: "p1"},
		Health: healthy,
	}
	crashingPod := catalogs.ObservedResource{
		ResourceRef: catalogs.ResourceRef{Version: "v1", Kind: "Pod", Namespace: PrometheusNamespace,
			Name: "prometheus-op-kube-prometh-operator-0", UID: "pod1"},
		Parents: []catalogs.ResourceRef{{Group: "apps", Kind: "ReplicaSet", Name: "prometheus-op-kube-prometh-operator-1"}},
		Health:  degraded,
		Info:    map[string]string{catalogs.InfoStatusReason: crashLoopBackOff},
	}
	// The chart's one Alertmanager replica, crash-looping under its StatefulSet, which Argo
	// CD keeps Progressing while it waits for the Pod.
	statefulSet := catalogs.ObservedResource{
		ResourceRef: catalogs.ResourceRef{Group: "apps", Version: "v1", Kind: "StatefulSet",
			Namespace: PrometheusNamespace, Name: "alertmanager-prometheus-op-kube-prometh-alertmanager", UID: "s1"},
		Health:        progressing,
		HealthMessage: "Waiting for 1 pods to be ready...",
	}
	crashingAlertmanagerPod := catalogs.ObservedResource{
		ResourceRef: catalogs.ResourceRef{Version: "v1", Kind: "Pod", Namespace: PrometheusNamespace,
			Name: "alertmanager-prometheus-op-kube-prometh-alertmanager-0", UID: "pod2"},
		Parents:       []catalogs.ResourceRef{statefulSet.ResourceRef},
		Health:        degraded,
		HealthMessage: "back-off 40s restarting failed container=alertmanager",
		Info:          map[string]string{catalogs.InfoStatusReason: crashLoopBackOff},
	}
	ownedAlertmanager := alertmanager
	ownedAlertmanager.Parents = []catalogs.ResourceRef{{Group: "example.com", Kind: "Owner", Name: "o"}}

	// What #343 left behind: prometheus-operator rejects the config and never creates the
	// StatefulSet.
	reconcileFailed := condition(conditionReconciled, conditionFalse, "ReconciliationFailed",
		`provision alertmanager configuration: failed to initialize from secret: undefined receiver "null" used in route`)
	statefulSetNotFound := condition(conditionAvailable, conditionFalse, "StatefulSetNotFound", "")
	// prometheus-operator's message for a Pod that is not ready is the message of its first
	// False condition.
	noPodReady := condition(conditionAvailable, conditionFalse, "NoPodReady",
		"pod alertmanager-prometheus-op-kube-prometh-alertmanager-0: "+
			"containers with unready status: [alertmanager config-reloader]")
	reconciledOK := condition(conditionReconciled, conditionTrue, "", "")
	availableOK := condition(conditionAvailable, conditionTrue, "", "")

	for _, tc := range []struct {
		name        string
		aggregate   string
		resources   catalogs.ObservedResources
		reader      *reader
		wantHealth  v1alpha1.ComponentHealth
		wantReason  string
		wantMessage string // a substring of the message
		wantReads   int
	}{
		{
			name:       "no Alertmanager rendered: DefaultHealth",
			aggregate:  healthy,
			resources:  catalogs.ObservedResources{prometheus},
			reader:     &reader{},
			wantHealth: v1alpha1.ComponentHealthHealthy,
		},
		{
			name:      "reconciled and available",
			aggregate: healthy,
			resources: catalogs.ObservedResources{prometheus, alertmanager},
			reader: &reader{objects: map[string]map[string]any{
				alertmanagerKey: alertmanagerAt(2, reconciledOK, availableOK)}},
			wantHealth:  v1alpha1.ComponentHealthHealthy,
			wantMessage: "is available",
			wantReads:   1,
		},
		{
			name:      "the config fails to reconcile while Argo CD reports Healthy (#371)",
			aggregate: healthy,
			resources: catalogs.ObservedResources{prometheus, alertmanager},
			reader: &reader{objects: map[string]map[string]any{
				alertmanagerKey: alertmanagerAt(2, reconcileFailed, statefulSetNotFound)}},
			wantHealth:  v1alpha1.ComponentHealthDegraded,
			wantReason:  "ReconciliationFailed",
			wantMessage: `undefined receiver "null" used in route`,
			wantReads:   1,
		},
		{
			name:      "reconciled, before the operator sees the StatefulSet it created",
			aggregate: healthy,
			resources: catalogs.ObservedResources{alertmanager},
			reader: &reader{objects: map[string]map[string]any{
				alertmanagerKey: alertmanagerAt(2, reconciledOK, statefulSetNotFound)}},
			wantHealth:  v1alpha1.ComponentHealthProgressing,
			wantReason:  "StatefulSetNotFound",
			wantMessage: "Available is False",
			wantReads:   1,
		},
		{
			name:      "reconciled, while the Pod starts",
			aggregate: healthy,
			resources: catalogs.ObservedResources{alertmanager},
			reader: &reader{objects: map[string]map[string]any{
				alertmanagerKey: alertmanagerAt(2, reconciledOK, noPodReady)}},
			wantHealth:  v1alpha1.ComponentHealthProgressing,
			wantReason:  "NoPodReady",
			wantMessage: "containers with unready status: [alertmanager config-reloader]",
			wantReads:   1,
		},
		{
			name:      "reconciled, with the Pod crash-looping: Degraded through DefaultHealth",
			aggregate: progressing,
			resources: catalogs.ObservedResources{alertmanager, statefulSet, crashingAlertmanagerPod},
			reader: &reader{objects: map[string]map[string]any{
				alertmanagerKey: alertmanagerAt(2, reconciledOK, noPodReady)}},
			wantHealth:  v1alpha1.ComponentHealthDegraded,
			wantReason:  crashLoopBackOff,
			wantMessage: "back-off 40s restarting failed container=alertmanager",
			// The Pod is read for its reason, then the Alertmanager.
			wantReads: 2,
		},
		{
			name:      "some Pods not ready",
			aggregate: healthy,
			resources: catalogs.ObservedResources{alertmanager},
			reader: &reader{objects: map[string]map[string]any{alertmanagerKey: alertmanagerAt(2, reconciledOK,
				condition(conditionAvailable, "Degraded", "SomePodsNotReady", "1/2 pods ready"))}},
			wantHealth:  v1alpha1.ComponentHealthProgressing,
			wantReason:  "SomePodsNotReady",
			wantMessage: "1/2 pods ready",
			wantReads:   1,
		},
		{
			name:      "reconcile status unknown",
			aggregate: healthy,
			resources: catalogs.ObservedResources{alertmanager},
			reader: &reader{objects: map[string]map[string]any{alertmanagerKey: alertmanagerAt(2,
				condition(conditionReconciled, "Unknown", "", ""), availableOK)}},
			wantHealth:  v1alpha1.ComponentHealthProgressing,
			wantMessage: "Reconciled is Unknown",
			wantReads:   1,
		},
		{
			name:        "not reconciled yet",
			aggregate:   healthy,
			resources:   catalogs.ObservedResources{alertmanager},
			reader:      &reader{objects: map[string]map[string]any{alertmanagerKey: alertmanagerAt(1)}},
			wantHealth:  v1alpha1.ComponentHealthProgressing,
			wantMessage: waitingMessage,
			wantReads:   1,
		},
		{
			name:      "conditions from before the latest spec change",
			aggregate: healthy,
			resources: catalogs.ObservedResources{alertmanager},
			reader: &reader{objects: map[string]map[string]any{
				alertmanagerKey: alertmanagerAt(3, reconciledOK, availableOK)}},
			wantHealth:  v1alpha1.ComponentHealthProgressing,
			wantMessage: waitingMessage,
			wantReads:   1,
		},
		{
			name:      "a failed reconcile is stale once the spec changes again",
			aggregate: healthy,
			resources: catalogs.ObservedResources{alertmanager},
			reader: &reader{objects: map[string]map[string]any{
				alertmanagerKey: alertmanagerAt(3, reconcileFailed, statefulSetNotFound)}},
			wantHealth:  v1alpha1.ComponentHealthProgressing,
			wantMessage: waitingMessage,
			wantReads:   1,
		},
		{
			name:        "unreadable: DefaultHealth with the reason added",
			aggregate:   healthy,
			resources:   catalogs.ObservedResources{alertmanager},
			reader:      &reader{err: errors.New("connection refused")},
			wantHealth:  v1alpha1.ComponentHealthHealthy,
			wantReason:  ReasonAlertmanagerUnreadable,
			wantMessage: "connection refused",
			wantReads:   1,
		},
		{
			name:        "gone",
			aggregate:   healthy,
			resources:   catalogs.ObservedResources{alertmanager},
			reader:      &reader{},
			wantHealth:  v1alpha1.ComponentHealthHealthy,
			wantReason:  ReasonAlertmanagerUnreadable,
			wantMessage: "no longer exists",
			wantReads:   1,
		},
		{
			name:      "a Pod that already explains a Degraded component keeps its reason",
			aggregate: degraded,
			resources: catalogs.ObservedResources{alertmanager, crashingPod},
			reader: &reader{objects: map[string]map[string]any{
				alertmanagerKey: alertmanagerAt(2, reconcileFailed, statefulSetNotFound)}},
			wantHealth: v1alpha1.ComponentHealthDegraded,
			wantReason: crashLoopBackOff,
			// The Pod is read for its reason, then the Alertmanager.
			wantReads: 2,
		},
		{
			name:      "Argo CD's worse health wins over a healthy Alertmanager",
			aggregate: degraded,
			resources: catalogs.ObservedResources{
				{ResourceRef: prometheus.ResourceRef, Health: degraded, HealthMessage: "0/1 ready"}, alertmanager},
			reader: &reader{objects: map[string]map[string]any{
				alertmanagerKey: alertmanagerAt(2, reconciledOK, availableOK)}},
			wantHealth:  v1alpha1.ComponentHealthDegraded,
			wantMessage: "Prometheus prometheus-op-kube-prometh-prometheus: 0/1 ready",
			wantReads:   1,
		},
		{
			name:       "an Alertmanager the chart did not render is not read",
			aggregate:  healthy,
			resources:  catalogs.ObservedResources{ownedAlertmanager},
			reader:     &reader{},
			wantHealth: v1alpha1.ComponentHealthHealthy,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Health(t.Context(), v1alpha1.ComponentEntry{Chart: Chart},
				catalogs.Observation{ApplicationHealth: tc.aggregate, Resources: tc.resources, Reader: tc.reader})
			if got.Status != tc.wantHealth || got.Reason != tc.wantReason || !strings.Contains(got.Message, tc.wantMessage) {
				t.Errorf("Health() = %+v, want status %s, reason %q, message containing %q",
					got, tc.wantHealth, tc.wantReason, tc.wantMessage)
			}
			if tc.reader.reads != tc.wantReads {
				t.Errorf("Health() made %d reads, want %d", tc.reader.reads, tc.wantReads)
			}
		})
	}
}
