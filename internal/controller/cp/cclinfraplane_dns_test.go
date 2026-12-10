/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package cp

// Plain table tests for every address form the operator rejects or rewrites. The
// CCLClusterConfig schema accepts them all, so the controller suite covers one end to end.

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	cclusternvidiacomv1alpha1 "github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	externaldnsv1alpha1 "github.com/NVIDIA/ccluster/internal/api/externaldns/v1alpha1"
)

func TestWildcardEndpointsRejectInvalidAddresses(t *testing.T) {
	const domain = "gpu-a.infra.example.com"
	valid := cclusternvidiacomv1alpha1.LoadBalancerStatus{Name: ingressLoadBalancer, IP: lbIP}
	validRecord := externaldnsv1alpha1.Endpoint{
		DNSName: "*.ingress." + domain, RecordType: "A", Targets: []string{lbIP}, RecordTTL: wildcardTTLSeconds,
	}

	for _, tc := range []struct {
		name    string
		lb      cclusternvidiacomv1alpha1.LoadBalancerStatus
		invalid string
		record  *externaldnsv1alpha1.Endpoint
	}{
		{name: "ip that is not an IP address", lb: lbStatus("lb.example.com", ""),
			invalid: `ip "lb.example.com" is not an IP address`},
		{name: "ip with a zone", lb: lbStatus("fe80::1%eth0", ""),
			invalid: `ip "fe80::1%eth0" has a zone`},
		{name: "uppercase hostname", lb: lbStatus("", "LB.example.com"),
			invalid: `hostname "LB.example.com" is not a DNS name`},
		{name: "hostname with a trailing dot", lb: lbStatus("", "lb.example.com."),
			invalid: `hostname "lb.example.com." is not a DNS name`},
		{name: "hostname that is an IP address", lb: lbStatus("", otherLBIP),
			invalid: "hostname " + strconv.Quote(otherLBIP) + " is an IP address"},
		{name: "invalid hostname beside a valid ip", lb: lbStatus(otherLBIP, "lb.example.com."),
			invalid: `hostname "lb.example.com." is not a DNS name`},
		{name: "IPv4-mapped IPv6 ip is published as IPv4", lb: lbStatus("::ffff:"+otherLBIP, ""),
			record: &externaldnsv1alpha1.Endpoint{DNSName: "*.api." + domain, RecordType: "A",
				Targets: []string{otherLBIP}, RecordTTL: wildcardTTLSeconds}},
		{name: "non-canonical IPv6 ip is published canonical", lb: lbStatus("2001:DB8:0::20", ""),
			record: &externaldnsv1alpha1.Endpoint{DNSName: "*.api." + domain, RecordType: "AAAA",
				Targets: []string{"2001:db8::20"}, RecordTTL: wildcardTTLSeconds}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			endpoints, invalid := wildcardEndpoints(domain, &cclusternvidiacomv1alpha1.CCLClusterConfigStatus{
				LoadBalancers: []cclusternvidiacomv1alpha1.LoadBalancerStatus{tc.lb, valid},
			})

			want := []externaldnsv1alpha1.Endpoint{validRecord}
			if tc.record != nil {
				want = []externaldnsv1alpha1.Endpoint{*tc.record, validRecord}
			}
			if !slices.Equal(describeRecords(endpoints), describeRecords(want)) {
				t.Errorf("records = %q, want %q", describeRecords(endpoints), describeRecords(want))
			}
			switch {
			case tc.invalid == "" && len(invalid) > 0:
				t.Errorf("invalid = %q, want none", invalid)
			case tc.invalid != "" && (len(invalid) != 1 || !strings.Contains(invalid[0], tc.invalid)):
				t.Errorf("invalid = %q, want one containing %q", invalid, tc.invalid)
			}
		})
	}
}

func lbStatus(ip, hostname string) cclusternvidiacomv1alpha1.LoadBalancerStatus {
	return cclusternvidiacomv1alpha1.LoadBalancerStatus{Name: apiLoadBalancer, IP: ip, Hostname: hostname}
}

// TestSchemaRejectedLoadBalancers: an entry the schema of status.clusterConfig rejects,
// which an infra-plane cluster on an older CRD or operator can still report, is left out
// of both the copy and the published records, and reported. The copy and the records
// stay in agreement.
func TestSchemaRejectedLoadBalancers(t *testing.T) {
	const domain = "gpu-a.team-a.example.com"
	const rejectedIP = "192.0.2.50"
	many := make([]cclusternvidiacomv1alpha1.LoadBalancerStatus, cclusternvidiacomv1alpha1.MaxLoadBalancers+1)
	for i := range many {
		many[i] = cclusternvidiacomv1alpha1.LoadBalancerStatus{Name: fmt.Sprintf("lb-%03d", i), IP: rejectedIP}
	}
	for _, tc := range []struct {
		name         string
		lbs          []cclusternvidiacomv1alpha1.LoadBalancerStatus
		wantNames    []string
		wantRejected string
	}{
		{
			name: "empty name",
			lbs: []cclusternvidiacomv1alpha1.LoadBalancerStatus{
				{IP: rejectedIP}, {Name: ingressLoadBalancer, IP: "192.0.2.51"}},
			wantNames:    []string{ingressLoadBalancer},
			wantRejected: `"": name must be 1 to 63 characters`,
		},
		{
			name: "a name listed twice",
			lbs: []cclusternvidiacomv1alpha1.LoadBalancerStatus{
				{Name: ingressLoadBalancer, IP: rejectedIP}, {Name: ingressLoadBalancer, IP: "192.0.2.51"}},
			wantNames:    []string{ingressLoadBalancer},
			wantRejected: strconv.Quote(ingressLoadBalancer) + ": listed more than once",
		},
		{
			name:         "past the limit",
			lbs:          many,
			wantNames:    nil, // checked by count below
			wantRejected: fmt.Sprintf(`"lb-%03d": past the limit`, cclusternvidiacomv1alpha1.MaxLoadBalancers),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reported := &cclusternvidiacomv1alpha1.CCLClusterConfigStatus{LoadBalancers: tc.lbs}
			copied := admittedClusterConfig(reported)
			endpoints, invalid := wildcardEndpoints(domain, reported)

			names := make([]string, len(copied.LoadBalancers))
			for i, lb := range copied.LoadBalancers {
				names[i] = lb.Name
			}
			if tc.wantNames != nil && !slices.Equal(names, tc.wantNames) {
				t.Errorf("copied %q, want %q", names, tc.wantNames)
			}
			if len(names) > cclusternvidiacomv1alpha1.MaxLoadBalancers {
				t.Errorf("copied %d LoadBalancers, more than the schema's %d", len(names), cclusternvidiacomv1alpha1.MaxLoadBalancers)
			}
			if len(endpoints) != len(copied.LoadBalancers) {
				t.Fatalf("published %d records for %d copied LoadBalancers", len(endpoints), len(copied.LoadBalancers))
			}
			for i, endpoint := range endpoints {
				if want := "*." + copied.LoadBalancers[i].Name + "." + domain; endpoint.DNSName != want {
					t.Errorf("record %d is %s, want %s", i, endpoint.DNSName, want)
				}
			}
			if !slices.ContainsFunc(invalid, func(s string) bool { return strings.Contains(s, tc.wantRejected) }) {
				t.Errorf("invalid = %q, want one containing %q", invalid, tc.wantRejected)
			}
			if len(reported.LoadBalancers) != len(tc.lbs) {
				t.Errorf("admittedClusterConfig changed its argument")
			}
		})
	}
}
