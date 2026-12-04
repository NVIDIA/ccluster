/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package deployments

import (
	"context"
	"fmt"
	"slices"

	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	"github.com/NVIDIA/ccluster/catalogs"
)

// ReasonHostnameConflict: another ListenerSet on the shared Gateway already serves the
// deployment's host, so the Gateway does not serve the deployment. It is the reason Gateway
// API sets on the listener's Conflicted condition.
const ReasonHostnameConflict = "HostnameConflict"

// WithHostnameConflict returns health, or Degraded with ReasonHostnameConflict if that is
// worse and the Gateway rejected the listener of the ListenerSet that
// catalogs/deployments/edge renders. The Gateway gives a hostname to the ListenerSet that
// claimed it first, so the deployment created later is the one rejected. Argo CD has no
// health check for a ListenerSet, and keeps the HTTPRoute on a rejected one Progressing
// with no reason, because the Gateway writes no parent status for it.
//
// It reads the ListenerSet only when a conflict would change health. It returns health
// unchanged when the tree has no ListenerSet, as for a revision that rendered an Ingress,
// when the read fails, and when the condition predates the current spec.
func WithHostnameConflict(ctx context.Context, observed catalogs.Observation, health catalogs.Health) catalogs.Health {
	if !catalogs.Worse(v1alpha1.ComponentHealthDegraded, health.Status) {
		return health
	}
	i := slices.IndexFunc(observed.Resources, func(r catalogs.ObservedResource) bool {
		return r.Group == "gateway.networking.k8s.io" && r.Kind == "ListenerSet" && r.Rendered()
	})
	if i < 0 {
		return health
	}
	ref := observed.Resources[i].ResourceRef
	obj, err := observed.Reader.Get(ctx, ref)
	if err != nil || obj == nil {
		return health
	}

	var listenerSet struct {
		Spec struct {
			Listeners []struct {
				Name     string `json:"name"`
				Hostname string `json:"hostname"`
			} `json:"listeners"`
		} `json:"spec"`
		Status struct {
			Listeners []struct {
				Name       string             `json:"name"`
				Conditions []metav1.Condition `json:"conditions"`
			} `json:"listeners"`
		} `json:"status"`
	}
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, &listenerSet); err != nil {
		return health
	}
	hostnames := map[string]string{}
	for _, l := range listenerSet.Spec.Listeners {
		hostnames[l.Name] = l.Hostname
	}
	for _, status := range listenerSet.Status.Listeners {
		conflicted := apimeta.FindStatusCondition(status.Conditions, "Conflicted")
		if conflicted == nil || conflicted.Status != metav1.ConditionTrue || conflicted.Reason != ReasonHostnameConflict {
			continue
		}
		// A condition from before the latest spec change can name a hostname the spec no
		// longer has. 0 means a controller that does not set it.
		if conflicted.ObservedGeneration > 0 && conflicted.ObservedGeneration < obj.GetGeneration() {
			continue
		}
		return catalogs.Health{
			Status: v1alpha1.ComponentHealthDegraded,
			Reason: ReasonHostnameConflict,
			Message: fmt.Sprintf("ListenerSet %s: another ListenerSet on the Gateway already serves %s",
				ref.Name, hostnames[status.Name]),
		}
	}
	return health
}
