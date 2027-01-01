/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package cp

// Plain table tests for every address form the operator rejects or rewrites. The
// CCLClusterConfig schema accepts them all, so the controller suite covers one end to end.

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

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

// maxConditionMessage is the longest message metav1.Condition allows. A status write with
// a longer one is rejected whole.
const maxConditionMessage = 32768

// dnsName returns a DNS name of exactly n characters, made of labels of c no longer than a
// DNS label may be.
func dnsName(c string, n int) string {
	var labels []string
	for n > 0 {
		size := min(n, validation.DNS1123LabelMaxLength)
		if n > size && n-size == 1 {
			// A lone character after the dot would need a dot of its own.
			size--
		}
		labels = append(labels, strings.Repeat(c, size))
		n -= size + 1
	}
	return strings.Join(labels, ".")
}

// TestDNSReadyMessageBounded: whatever the infra plane reports, every DNSReady message
// reconcileDNS writes stays within the 32768 characters a condition allows, also behind
// the note added while the plane is unavailable. Every length is at its field's limit:
// the plane's name, its namespace and the DNSEndpoint namespace 63 characters, a domain up
// to 253, LoadBalancer names 63 and hostnames 253. Listed in full, the 1000 invalid
// LoadBalancers alone would take about a million characters.
func TestDNSReadyMessageBounded(t *testing.T) {
	const many = 1000
	label := strings.Repeat("p", validation.DNS1123LabelMaxLength)
	hostname := dnsName("h", validation.DNS1123SubdomainMaxLength)

	// The longest invalid entry: a name that is not a DNS label and makes the record's
	// name too long, and a valid IP next to a hostname that is not a DNS name.
	invalid := func(i int) cclusternvidiacomv1alpha1.LoadBalancerStatus {
		return cclusternvidiacomv1alpha1.LoadBalancerStatus{
			Name: fmt.Sprintf("%s_%04d", strings.Repeat("N", validation.DNS1123LabelMaxLength-5), i),
			IP:   "192.0.2.1", Hostname: strings.ToUpper(hostname),
		}
	}
	// The longest record: a 253-character name pointing at a 253-character hostname. A
	// domain of 249 leaves room for the 36 one-character LoadBalancer names, and one of
	// 246 for 1000 four-character names.
	shortRecords := func() []cclusternvidiacomv1alpha1.LoadBalancerStatus {
		const names = "abcdefghijklmnopqrstuvwxyz0123456789"
		lbs := make([]cclusternvidiacomv1alpha1.LoadBalancerStatus, len(names))
		for i, c := range names {
			lbs[i] = cclusternvidiacomv1alpha1.LoadBalancerStatus{Name: string(c), Hostname: hostname}
		}
		return lbs
	}
	manyRecords := func() []cclusternvidiacomv1alpha1.LoadBalancerStatus {
		lbs := make([]cclusternvidiacomv1alpha1.LoadBalancerStatus, many)
		for i := range lbs {
			lbs[i] = cclusternvidiacomv1alpha1.LoadBalancerStatus{Name: fmt.Sprintf("r%03d", i), Hostname: hostname}
		}
		return lbs
	}
	invalids := func() []cclusternvidiacomv1alpha1.LoadBalancerStatus {
		lbs := make([]cclusternvidiacomv1alpha1.LoadBalancerStatus, many)
		for i := range lbs {
			lbs[i] = invalid(i)
		}
		return lbs
	}

	for _, tc := range []struct {
		name string
		// domain is the plane's domain length: 253, the most a domain may be, or less,
		// to leave room for the records.
		domain int
		lbs    []cclusternvidiacomv1alpha1.LoadBalancerStatus
		// wantReasons are the reasons while external-dns has not read the DNSEndpoint, if
		// there is one, and once it has.
		wantReasons []string
	}{
		{
			name:        "invalid LoadBalancers and no record",
			domain:      validation.DNS1123SubdomainMaxLength,
			lbs:         invalids(),
			wantReasons: []string{cclusternvidiacomv1alpha1.CCLInfraPlaneReasonInvalidLoadBalancer},
		},
		{
			// The longest message: the longest records and, with the longest domain that
			// leaves room for them, the longest invalid entries.
			name:   "records and invalid LoadBalancers",
			domain: validation.DNS1123SubdomainMaxLength - 4,
			lbs:    append(shortRecords(), invalids()...),
			wantReasons: []string{cclusternvidiacomv1alpha1.CCLInfraPlaneReasonPending,
				cclusternvidiacomv1alpha1.CCLInfraPlaneReasonInvalidLoadBalancer},
		},
		{
			name:   "records alone",
			domain: validation.DNS1123SubdomainMaxLength - 7,
			lbs:    manyRecords(),
			wantReasons: []string{cclusternvidiacomv1alpha1.CCLInfraPlaneReasonPending,
				cclusternvidiacomv1alpha1.CCLInfraPlaneReasonPublished},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			scheme := runtime.NewScheme()
			if err := externaldnsv1alpha1.AddToScheme(scheme); err != nil {
				t.Fatal(err)
			}
			c := fake.NewClientBuilder().WithScheme(scheme).
				WithStatusSubresource(&externaldnsv1alpha1.DNSEndpoint{}).Build()
			r := &CCLInfraPlaneReconciler{
				Client: c, Scheme: scheme, DNSEnabled: true,
				DNSEndpointNamespace: strings.Repeat("e", validation.DNS1123LabelMaxLength),
				// The domain is "<name>.<namespace>.<BaseDomain>".
				BaseDomain: dnsName("b", tc.domain-2*(validation.DNS1123LabelMaxLength+1)),
			}
			infraPlane := &cclusternvidiacomv1alpha1.CCLInfraPlane{
				ObjectMeta: metav1.ObjectMeta{Name: label, Namespace: label, Generation: 1},
			}
			if got := len(r.domainOf(infraPlane)); got != tc.domain {
				t.Fatalf("domain is %d characters, want %d", got, tc.domain)
			}
			clusterConfig := &cclusternvidiacomv1alpha1.CCLClusterConfigStatus{LoadBalancers: tc.lbs}

			// The fake client keeps metadata.generation as written, so the test sets it, and
			// the generation external-dns last read, once reconcileDNS has written the
			// DNSEndpoint.
			readGeneration := func(generation, observed int64) {
				t.Helper()
				var dnsEndpoint externaldnsv1alpha1.DNSEndpoint
				key := client.ObjectKey{Namespace: r.DNSEndpointNamespace, Name: dnsEndpointName(label, label)}
				if err := c.Get(ctx, key, &dnsEndpoint); err != nil {
					t.Fatal(err)
				}
				dnsEndpoint.Generation = generation
				if err := c.Update(ctx, &dnsEndpoint); err != nil {
					t.Fatal(err)
				}
				dnsEndpoint.Status.ObservedGeneration = observed
				if err := c.Status().Update(ctx, &dnsEndpoint); err != nil {
					t.Fatal(err)
				}
			}

			for i, wantReason := range tc.wantReasons {
				switch {
				case len(tc.wantReasons) == 1:
				case i == 0:
					if _, err := r.reconcileDNS(ctx, infraPlane, clusterConfig); err != nil {
						t.Fatal(err)
					}
					readGeneration(2, 1)
				default:
					readGeneration(2, 2)
				}
				condition, err := r.reconcileDNS(ctx, infraPlane, clusterConfig)
				if err != nil {
					t.Fatal(err)
				}
				if condition.Reason != wantReason {
					t.Fatalf("reason %s, want %s: %.300s", condition.Reason, wantReason, condition.Message)
				}
				t.Logf("%s: %d characters", condition.Reason, len(condition.Message))
				if n := len(dnsNotUpdatedMessage + condition.Message); n >= maxConditionMessage {
					t.Errorf("%s message is %d characters with the unavailable note, want under %d",
						condition.Reason, n, maxConditionMessage)
				}
			}
		})
	}
}
