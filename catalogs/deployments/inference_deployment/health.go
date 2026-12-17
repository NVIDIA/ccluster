/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package inferencedeployment

import (
	"context"

	"github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	"github.com/NVIDIA/ccluster/catalogs"
	"github.com/NVIDIA/ccluster/catalogs/deployments"
)

// Health judges an inference deployment as DefaultHealth does, and Degraded when another
// deployment's ListenerSet already serves its host; see deployments.WithHostnameConflict.
func Health(ctx context.Context, entry v1alpha1.ComponentEntry, observed catalogs.Observation) catalogs.Health {
	return deployments.WithHostnameConflict(ctx, observed, catalogs.DefaultHealth(ctx, entry, observed))
}
