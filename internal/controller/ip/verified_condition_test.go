/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package ip

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"

	cclusternvidiacomv1alpha1 "github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	"github.com/NVIDIA/ccluster/internal/controller/boundedlist"
	verifierregistry "github.com/NVIDIA/ccluster/internal/registry/verifier_registry"
)

// maxConditionMessage is the longest message metav1.Condition allows. A status write with
// a longer one is rejected whole.
const maxConditionMessage = 32768

// conflictOn is a conflict over value among n Services named svc-00, svc-01, ... in the
// default namespace.
func conflictOn(value string, n int) loadBalancerConflict {
	c := loadBalancerConflict{name: value}
	for i := range n {
		c.services = append(c.services, fmt.Sprintf("default/svc-%02d", i))
	}
	return c
}

func TestVerifiedCondition(t *testing.T) {
	const allVerified = "All 3 cluster_base components are installed and configured"
	failing := []failure{{chart: "catalogs/cluster_base/a", err: errors.New("not ready")}}
	conflict := conflictOn("ingress", 2)
	manyConflicts := make([]loadBalancerConflict, boundedlist.Limit+2)
	for i := range manyConflicts {
		manyConflicts[i] = conflictOn(fmt.Sprintf("lb-%02d", i), 2)
	}
	firstConflicts := make([]string, boundedlist.Limit)
	for i := range firstConflicts {
		firstConflicts[i] = fmt.Sprintf(`"lb-%02d" is on default/svc-00, default/svc-01`, i)
	}

	for _, tt := range []struct {
		name        string
		failing     []failure
		conflicts   []loadBalancerConflict
		wantStatus  metav1.ConditionStatus
		wantReason  string
		wantMessage string
	}{
		{
			name:        "all verified",
			wantStatus:  metav1.ConditionTrue,
			wantReason:  cclusternvidiacomv1alpha1.CCLClusterConfigReasonComponentsVerified,
			wantMessage: allVerified,
		},
		{
			name:       "a failing component",
			failing:    failing,
			wantStatus: metav1.ConditionFalse,
			wantReason: cclusternvidiacomv1alpha1.CCLClusterConfigReasonComponentsNotVerified,
			wantMessage: "2 of 3 cluster_base components verified; failing: " +
				"catalogs/cluster_base/a (not ready)",
		},
		{
			name:       "a conflict",
			conflicts:  []loadBalancerConflict{conflict},
			wantStatus: metav1.ConditionFalse,
			wantReason: cclusternvidiacomv1alpha1.CCLClusterConfigReasonLoadBalancerConflict,
			wantMessage: allVerified + `; conflicting LoadBalancers: "ingress" is on default/svc-00, ` +
				"default/svc-01",
		},
		{
			name:       "a failing component takes the reason, and the conflict is still listed",
			failing:    failing,
			conflicts:  []loadBalancerConflict{conflict},
			wantStatus: metav1.ConditionFalse,
			wantReason: cclusternvidiacomv1alpha1.CCLClusterConfigReasonComponentsNotVerified,
			wantMessage: "2 of 3 cluster_base components verified; failing: " +
				`catalogs/cluster_base/a (not ready); conflicting LoadBalancers: "ingress" is on ` +
				"default/svc-00, default/svc-01",
		},
		{
			name:       "the first conflicts, then how many more",
			conflicts:  manyConflicts,
			wantStatus: metav1.ConditionFalse,
			wantReason: cclusternvidiacomv1alpha1.CCLClusterConfigReasonLoadBalancerConflict,
			wantMessage: allVerified + "; conflicting LoadBalancers: " +
				strings.Join(firstConflicts, "; ") + "; and 2 more",
		},
		{
			name:       "the first Services of a conflict, then how many more",
			conflicts:  []loadBalancerConflict{conflictOn("ingress", boundedlist.Limit+3)},
			wantStatus: metav1.ConditionFalse,
			wantReason: cclusternvidiacomv1alpha1.CCLClusterConfigReasonLoadBalancerConflict,
			wantMessage: allVerified + `; conflicting LoadBalancers: "ingress" is on ` +
				strings.Join(conflictOn("ingress", boundedlist.Limit).services, ", ") + ", and 3 more",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			condition := verifiedCondition(3, tt.failing, tt.conflicts)
			if condition.Type != cclusternvidiacomv1alpha1.CCLClusterConfigConditionVerified ||
				condition.Status != tt.wantStatus || condition.Reason != tt.wantReason {
				t.Errorf("got %s=%s/%s, want Verified=%s/%s",
					condition.Type, condition.Status, condition.Reason, tt.wantStatus, tt.wantReason)
			}
			if condition.Message != tt.wantMessage {
				t.Errorf("message\n got %q\nwant %q", condition.Message, tt.wantMessage)
			}
		})
	}
}

// TestVerifiedMessageBounded: however many conflicts there are, and however many Services
// each has, the Verified message stays within the 32768 characters a condition allows.
// Every length is at its field's limit: label values, namespaces and Service names 63
// characters. The failing components' part is bounded by no field: it holds one entry per
// registered Verifier, with that Verifier's own error, and 256 characters each stands in
// for the longest of those. Listed in full, the 1000 conflicts of 1000 Services would take
// about 130 million characters.
func TestVerifiedMessageBounded(t *testing.T) {
	const many = 1000
	label := func(c string, i int) string {
		return fmt.Sprintf("%s%04d", strings.Repeat(c, validation.DNS1123LabelMaxLength-4), i)
	}
	services := make([]string, many)
	for i := range services {
		services[i] = label("n", i) + "/" + label("s", i)
	}
	conflicts := make([]loadBalancerConflict, many)
	for i := range conflicts {
		conflicts[i] = loadBalancerConflict{name: label("v", i), services: services}
	}
	charts := verifierregistry.Get().Charts()
	failing := make([]failure, len(charts))
	for i, chart := range charts {
		failing[i] = failure{chart: chart, err: errors.New(strings.Repeat("e", 256))}
	}

	for _, tt := range []struct {
		name    string
		failing []failure
	}{
		{name: "conflicts alone"},
		{name: "conflicts and every component failing", failing: failing},
	} {
		t.Run(tt.name, func(t *testing.T) {
			condition := verifiedCondition(len(charts), tt.failing, conflicts)
			t.Logf("%s: %d characters", condition.Reason, len(condition.Message))
			if n := len(condition.Message); n >= maxConditionMessage {
				t.Errorf("message is %d characters, want under %d", n, maxConditionMessage)
			}
		})
	}
}
