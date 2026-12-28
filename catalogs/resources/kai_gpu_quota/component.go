/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

// Package kaigpuquota describes one standalone KAI Queue. Unlike kai_gpu_queues,
// this chart renders no shared parent and can be managed independently per quota.
package kaigpuquota

import (
	"fmt"

	"k8s.io/apimachinery/pkg/util/validation"

	v1alpha1 "github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	"github.com/NVIDIA/ccluster/catalogs"
)

const Chart = "catalogs/resources/kai_gpu_quota"

// Values is the complete desired configuration of one quota Queue.
type Values struct {
	// Name is the cluster-scoped Queue name, derived from the quota UID.
	Name string `json:"name"`
	// DisplayName is editable and never changes the Queue identity.
	DisplayName string `json:"displayName"`
	// QuotaUID identifies the owning CCLGPUQuota, not a user-facing name.
	QuotaUID string `json:"quotaUID"`
	// GPULimit sets both GPU quota and limit. -1 is unlimited, 0 admits no GPUs.
	GPULimit int64 `json:"gpuLimit"`
}

// New returns the chart entry. Its namespace records the Argo CD destination;
// the rendered Queue itself is cluster-scoped.
func New(namespace string, values Values) (v1alpha1.ComponentEntry, error) {
	return catalogs.Entry(Chart, namespace, values)
}

// Validate rejects missing identity and invalid whole-GPU limits.
func (v Values) Validate() error {
	if errs := validation.IsDNS1123Label(v.Name); len(errs) > 0 {
		return fmt.Errorf("name must be a DNS label: %v", errs)
	}
	if v.QuotaUID == "" || v.DisplayName == "" {
		return fmt.Errorf("quotaUID and displayName are required")
	}
	if v.GPULimit < -1 || v.GPULimit > 2147483647 {
		return fmt.Errorf("gpuLimit must be between -1 and 2147483647")
	}
	return nil
}
