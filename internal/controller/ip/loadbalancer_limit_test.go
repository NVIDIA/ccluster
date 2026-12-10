/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package ip

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	cclusternvidiacomv1alpha1 "github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
)

func TestVerifiedCondition(t *testing.T) {
	const allVerified = "All 3 cluster_base components are installed and configured"
	failing := []failure{{chart: "catalogs/cluster_base/a", err: errors.New("not ready")}}
	conflicts := []string{`"ingress" is on default/a, default/b`}
	leftOut := make([]string, 41)
	for i := range leftOut {
		leftOut[i] = fmt.Sprintf("zz-%02d", i)
	}
	over := overflow{found: 297, leftOut: leftOut}
	overflowMessage := `; found 297 LoadBalancers, kept the 256 oldest and left out "zz-00", "zz-01", ` +
		`"zz-02", "zz-03", "zz-04", "zz-05", "zz-06", "zz-07", "zz-08", "zz-09", and 31 more`

	for _, tt := range []struct {
		name        string
		failing     []failure
		conflicts   []string
		over        overflow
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
			name:        "overflow alone",
			over:        over,
			wantStatus:  metav1.ConditionFalse,
			wantReason:  cclusternvidiacomv1alpha1.CCLClusterConfigReasonLoadBalancerLimitExceeded,
			wantMessage: allVerified + overflowMessage,
		},
		{
			// Conflicts take the reason: the user must resolve them by hand.
			name:       "conflicts and overflow",
			conflicts:  conflicts,
			over:       over,
			wantStatus: metav1.ConditionFalse,
			wantReason: cclusternvidiacomv1alpha1.CCLClusterConfigReasonLoadBalancerConflict,
			wantMessage: allVerified + `; conflicting LoadBalancers: "ingress" is on default/a, default/b` +
				overflowMessage,
		},
		{
			name:       "failing components take precedence over both",
			failing:    failing,
			conflicts:  conflicts,
			over:       over,
			wantStatus: metav1.ConditionFalse,
			wantReason: cclusternvidiacomv1alpha1.CCLClusterConfigReasonComponentsNotVerified,
			wantMessage: "2 of 3 cluster_base components verified; failing: catalogs/cluster_base/a (not ready)" +
				`; conflicting LoadBalancers: "ingress" is on default/a, default/b` + overflowMessage,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := verifiedCondition(3, tt.failing, tt.conflicts, tt.over)
			if got.Status != tt.wantStatus || got.Reason != tt.wantReason || got.Message != tt.wantMessage {
				t.Errorf("verifiedCondition() = %s/%s %q\nwant %s/%s %q",
					got.Status, got.Reason, got.Message, tt.wantStatus, tt.wantReason, tt.wantMessage)
			}
		})
	}
}

// TestVerifiedConditionStaysBounded: however many conflicts and left-out LoadBalancers,
// the message stays far below the 32768 characters a condition may hold.
func TestVerifiedConditionStaysBounded(t *testing.T) {
	conflicts := make([]string, 5000)
	leftOut := make([]string, 5000)
	for i := range conflicts {
		conflicts[i] = fmt.Sprintf("%q is on %s/a, %s/b", strings.Repeat("x", 63), strings.Repeat("n", 63), strings.Repeat("n", 63))
		leftOut[i] = strings.Repeat("y", 63)
	}
	got := verifiedCondition(17, nil, conflicts, overflow{found: 5256, leftOut: leftOut})
	if len(got.Message) > 4096 {
		t.Fatalf("message is %d characters, want at most 4096", len(got.Message))
	}
}

// TestObserveLoadBalancersKeepsTheOldest: past MaxLoadBalancers the oldest Services are
// kept, the label value breaking ties, and the kept ones are listed by label value.
func TestObserveLoadBalancersKeepsTheOldest(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	service := func(name string, created time.Time) client.Object {
		return &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{
				Name: "svc-" + name, Namespace: metav1.NamespaceDefault, CreationTimestamp: metav1.NewTime(created),
				Labels: map[string]string{cclusternvidiacomv1alpha1.LabelLoadBalancer: name},
			},
			Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer},
		}
	}
	objects := make([]client.Object, 0, cclusternvidiacomv1alpha1.MaxLoadBalancers+2)
	// 255 old Services, all created in the same second, with values that sort last.
	for i := range cclusternvidiacomv1alpha1.MaxLoadBalancers - 1 {
		objects = append(objects, service(fmt.Sprintf("old-%03d", i), base))
	}
	// Two created a minute later, tied with each other: "new-a" sorts first, so it is
	// kept and "new-b" is left out.
	objects = append(objects, service("new-b", base.Add(time.Minute)), service("new-a", base.Add(time.Minute)))
	// The newest, whose value sorts first of all, is left out too: age decides, not order.
	objects = append(objects, service("aaa", base.Add(time.Hour)))

	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	r := &CCLClusterConfigReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()}

	loadBalancers, conflicts, over, err := r.observeLoadBalancers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 0 {
		t.Fatalf("conflicts = %q, want none", conflicts)
	}
	if over.found != cclusternvidiacomv1alpha1.MaxLoadBalancers+2 || !slices.Equal(over.leftOut, []string{"new-b", "aaa"}) {
		t.Fatalf("overflow = %+v, want 258 found and new-b, aaa left out", over)
	}
	names := make([]string, len(loadBalancers))
	for i, lb := range loadBalancers {
		names[i] = lb.Name
	}
	if len(names) != cclusternvidiacomv1alpha1.MaxLoadBalancers || names[0] != "new-a" || !slices.IsSorted(names) {
		t.Fatalf("kept %d LoadBalancers starting %q, want %d sorted by name starting new-a",
			len(names), names[:min(3, len(names))], cclusternvidiacomv1alpha1.MaxLoadBalancers)
	}
}

// TestObserveLoadBalancersAtTheLimit: exactly MaxLoadBalancers is no overflow.
func TestObserveLoadBalancersAtTheLimit(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	builder := fake.NewClientBuilder().WithScheme(scheme)
	for i := range cclusternvidiacomv1alpha1.MaxLoadBalancers {
		builder = builder.WithObjects(&corev1.Service{
			ObjectMeta: metav1.ObjectMeta{
				Name: fmt.Sprintf("svc-%03d", i), Namespace: metav1.NamespaceDefault,
				Labels: map[string]string{cclusternvidiacomv1alpha1.LabelLoadBalancer: fmt.Sprintf("lb-%03d", i)},
			},
			Spec: corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer},
		})
	}
	r := &CCLClusterConfigReconciler{Client: builder.Build()}
	loadBalancers, _, over, err := r.observeLoadBalancers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(loadBalancers) != cclusternvidiacomv1alpha1.MaxLoadBalancers || over.found != 0 || over.leftOut != nil {
		t.Fatalf("got %d LoadBalancers and overflow %+v, want %d and none", len(loadBalancers), over,
			cclusternvidiacomv1alpha1.MaxLoadBalancers)
	}
}
