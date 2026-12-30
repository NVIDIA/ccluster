/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

// Package networkoperator describes the values of catalogs/cluster_base/network_operator.
package networkoperator

import (
	cclusternvidiacomv1alpha1 "github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	"github.com/NVIDIA/ccluster/catalogs"
)

const (
	// Name is the component's name in a CCLComponentSet, and the key its values
	// nest under.
	Name = "network-operator"
	// Chart is the chart directory, relative to the repository root.
	Chart = "catalogs/cluster_base/network_operator"
)

// Values is the top-level values document for catalogs/cluster_base/network_operator.
type Values struct {
	NetworkOperator *ChartValues `json:"network-operator,omitempty"`
}

// ChartValues are the upstream network-operator values worth setting per cluster.
type ChartValues struct {
	// NFD is node feature discovery, which labels nodes by NIC. The chart ships it off,
	// because gpu_operator installs it. Where gpu_operator does not, turn on both fields.
	NFD *NFD `json:"nfd,omitempty"`
}

// NFD configures node feature discovery.
type NFD struct {
	// Enabled installs node feature discovery. The chart ships it off.
	Enabled *bool `json:"enabled,omitempty"`

	// DeployNodeFeatureRules creates the NodeFeatureRule that sets the pci-15b3.present
	// label on nodes with an NVIDIA NIC. Its CRD comes with node feature discovery. The
	// chart ships it off.
	DeployNodeFeatureRules *bool `json:"deployNodeFeatureRules,omitempty"`
}

// New returns the network-operator chart entry, installed into namespace with values.
// The zero Values means "chart defaults".
func New(
	namespace string,
	values Values,
) (cclusternvidiacomv1alpha1.ComponentEntry, error) {
	return catalogs.Entry(Chart, namespace, values)
}
