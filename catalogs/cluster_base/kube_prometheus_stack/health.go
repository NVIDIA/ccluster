/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package kubeprometheusstack

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	"github.com/NVIDIA/ccluster/catalogs"
)

// ReasonAlertmanagerUnreadable: an Alertmanager the chart rendered cannot be read, or is
// gone.
const ReasonAlertmanagerUnreadable = "AlertmanagerUnreadable"

// The condition types and statuses prometheus-operator writes on an Alertmanager. Available
// is True, Degraded (some Pods are not ready), False or Unknown; Reconciled is True, False
// or Unknown.
const (
	conditionAvailable  = "Available"
	conditionReconciled = "Reconciled"

	conditionTrue  = "True"
	conditionFalse = "False"
)

// Health judges kube-prometheus-stack by DefaultHealth and by the conditions
// prometheus-operator writes on each Alertmanager the chart renders. Argo CD has a health
// check for Prometheus but none for Alertmanager. An Alertmanager the operator cannot
// reconcile, such as one whose config routes to an undefined receiver, gets no StatefulSet
// on a first install and keeps its previous one on an update, so neither Argo CD nor the
// Pods show anything wrong. Reconciled=False is Degraded; anything short of both
// conditions True is Progressing, because Available is False on every install and Pod
// restart until a Pod is ready. A Pod that fails is in the tree under the StatefulSet, so
// DefaultHealth already makes the component Degraded for it. The worse health wins;
// on a tie an Alertmanager explains, unless a Pod already does. When an Alertmanager cannot
// be read, the health stays DefaultHealth's and only the reason is added. Without a
// rendered Alertmanager, as when the values disable it, the health is DefaultHealth's.
func Health(ctx context.Context, entry v1alpha1.ComponentEntry, observed catalogs.Observation) catalogs.Health {
	health := catalogs.DefaultHealth(ctx, entry, observed)
	for _, alertmanager := range observed.Resources.OfKind("monitoring.coreos.com", "Alertmanager") {
		if !alertmanager.Rendered() {
			continue
		}
		alertmanagerHealth, err := judgeAlertmanager(ctx, observed, alertmanager)
		if err != nil {
			if health.Reason == "" {
				health.Reason = ReasonAlertmanagerUnreadable
				health.Message = fmt.Sprintf("Alertmanager %s could not be read: %v", alertmanager.Name, err)
			}
			continue
		}
		if catalogs.Worse(alertmanagerHealth.Status, health.Status) ||
			(alertmanagerHealth.Status == health.Status && health.Reason == "") {
			health = alertmanagerHealth
		}
	}
	return health
}

// alertmanagerCondition is one of prometheus-operator's conditions. Its status is not a
// metav1.ConditionStatus, because Available can be Degraded.
type alertmanagerCondition struct {
	Type               string `json:"type"`
	Status             string `json:"status"`
	Reason             string `json:"reason"`
	Message            string `json:"message"`
	ObservedGeneration int64  `json:"observedGeneration"`
}

// judgeAlertmanager reads an Alertmanager and judges it by its Reconciled and Available
// conditions. It returns an error when it cannot read the Alertmanager, or it is gone.
func judgeAlertmanager(
	ctx context.Context, observed catalogs.Observation, alertmanager catalogs.ObservedResource,
) (catalogs.Health, error) {
	obj, err := observed.Reader.Get(ctx, alertmanager.ResourceRef)
	if err != nil {
		return catalogs.Health{}, err
	}
	if obj == nil {
		return catalogs.Health{}, errors.New("it no longer exists")
	}

	var status struct {
		Conditions []alertmanagerCondition `json:"conditions"`
	}
	raw, _, _ := unstructured.NestedMap(obj.Object, "status")
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &status); err != nil {
		return catalogs.Health{}, err
	}
	find := func(conditionType string) *alertmanagerCondition {
		i := slices.IndexFunc(status.Conditions, func(c alertmanagerCondition) bool { return c.Type == conditionType })
		if i < 0 {
			return nil
		}
		return &status.Conditions[i]
	}
	explain := func(health v1alpha1.ComponentHealth, c *alertmanagerCondition) catalogs.Health {
		message := c.Message
		if message == "" {
			message = fmt.Sprintf("%s is %s", c.Type, c.Status)
		}
		return catalogs.Health{
			Status:  health,
			Reason:  c.Reason,
			Message: fmt.Sprintf("Alertmanager %s: %s", alertmanager.Name, message),
		}
	}

	// Status written before the latest spec change does not count, and no condition at all
	// means prometheus-operator has not reported on the Alertmanager yet.
	reconciled, available := find(conditionReconciled), find(conditionAvailable)
	for _, c := range []*alertmanagerCondition{reconciled, available} {
		if c == nil || (c.ObservedGeneration > 0 && c.ObservedGeneration < obj.GetGeneration()) {
			return catalogs.Health{
				Status: v1alpha1.ComponentHealthProgressing,
				Message: fmt.Sprintf("Alertmanager %s: waiting for prometheus-operator to report "+
					"on the current spec", alertmanager.Name),
			}, nil
		}
	}

	switch {
	case reconciled.Status == conditionFalse:
		return explain(v1alpha1.ComponentHealthDegraded, reconciled), nil
	case reconciled.Status == conditionTrue && available.Status == conditionTrue:
		return catalogs.Health{
			Status:  v1alpha1.ComponentHealthHealthy,
			Message: fmt.Sprintf("Alertmanager %s is available", alertmanager.Name),
		}, nil
	case available.Status != conditionTrue:
		// False until a Pod is ready: StatefulSetNotFound right after the operator creates
		// the StatefulSet, then NoPodReady. Degraded while some Pods are not ready, as
		// during a rolling update, or Unknown.
		return explain(v1alpha1.ComponentHealthProgressing, available), nil
	default:
		// Reconciled is Unknown.
		return explain(v1alpha1.ComponentHealthProgressing, reconciled), nil
	}
}
