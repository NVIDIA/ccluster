/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package v1alpha1

import (
	"fmt"
	"net/netip"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

// CCLClusterConfigName is the only name a CCLClusterConfig may have. The kind is a
// cluster-scoped singleton: it describes the cluster the infra-plane operator runs in,
// and there is exactly one of those.
const CCLClusterConfigName = "cluster"

// CCLClusterConfigSpec defines the desired state of CCLClusterConfig
// +kubebuilder:title=CCLClusterConfigSpec
type CCLClusterConfigSpec struct {
	// domain is the cluster's DNS domain, which the infra-plane operator verifies the
	// cluster_base components against. For a cluster registered with a CCLInfraPlane, the
	// control-plane operator writes the plane's domain here:
	// "<name>.<namespace>.<base domain>". It must be a lowercase DNS name of at least two
	// labels, each at most 63 characters.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?(\.[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?)+$`
	Domain string `json:"domain"`
}

// CCLClusterConfigStatus defines the observed state of CCLClusterConfig. The
// control-plane operator also copies it, unchanged, into the status of the CCLInfraPlane
// that registers the cluster.
// +kubebuilder:title=CCLClusterConfigStatus
type CCLClusterConfigStatus struct {
	// conditions represent the current state of the infra-plane cluster's
	// CCLClusterConfig.
	//
	// Condition types reported by the infra-plane operator:
	//   - "Verified": every catalogs/cluster_base component is installed in this
	//     cluster and configured for it. When False, the message names the charts
	//     that failed verification, the LoadBalancer label values claimed by more
	//     than one Service (LoadBalancerConflict), or the labelled LoadBalancers
	//     left out past MaxLoadBalancers (LoadBalancerLimitExceeded).
	//
	// The status of each condition is one of True, False, or Unknown.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// observedGeneration is the CCLClusterConfig's .metadata.generation the conditions
	// were computed from.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// domain is the spec.domain the infra-plane operator last verified the cluster
	// against, in the same pass as observedGeneration. The control-plane operator copies
	// it, with the rest of this status, into the CCLInfraPlane that registers the cluster.
	// +optional
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?(\.[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?)+$`
	Domain string `json:"domain,omitempty"`

	// loadBalancers are the cluster's LoadBalancer Services labelled
	// ccluster.nvidia.com/loadbalancer, one per label value, as the infra-plane operator
	// last observed them, sorted by label value. A value carried by more than one Service
	// is left out and reported in the Verified condition. At most MaxLoadBalancers are
	// listed: past that the infra-plane operator keeps the oldest Services, so a new
	// LoadBalancer never pushes out one already published, and reports the rest in the
	// Verified condition.
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=256
	// +optional
	LoadBalancers []LoadBalancerStatus `json:"loadBalancers,omitempty"`
}

// MaxLoadBalancers is the most entries status.loadBalancers holds. It is the
// +kubebuilder:validation:MaxItems marker on CCLClusterConfigStatus.LoadBalancers, which
// cannot name a constant, so the two must be changed together. The control-plane operator
// copies the list into CCLInfraPlane status.clusterConfig, so it bounds both objects.
const MaxLoadBalancers = 256

// The condition types the infra-plane operator reports in CCLClusterConfig.status.
const (
	// CCLClusterConfigConditionVerified reports whether every cluster_base component
	// passed its Verifier against the spec.
	CCLClusterConfigConditionVerified = "Verified"
)

// The reasons of the CCLClusterConfig conditions.
const (
	// Verified.
	CCLClusterConfigReasonComponentsVerified    = "ComponentsVerified"
	CCLClusterConfigReasonComponentsNotVerified = "ComponentsNotVerified"
	// CCLClusterConfigReasonLoadBalancerConflict is reported when every component
	// verifies but more than one LoadBalancer Service carries the same
	// ccluster.nvidia.com/loadbalancer value.
	CCLClusterConfigReasonLoadBalancerConflict = "LoadBalancerConflict"
	// CCLClusterConfigReasonLoadBalancerLimitExceeded is reported when every component
	// verifies and no label value conflicts, but more than MaxLoadBalancers labelled
	// LoadBalancer Services exist: only the oldest MaxLoadBalancers are listed.
	CCLClusterConfigReasonLoadBalancerLimitExceeded = "LoadBalancerLimitExceeded"
)

// LoadBalancerStatus is the address of a LoadBalancer Service labelled
// ccluster.nvidia.com/loadbalancer, as the Service reports it. ip and hostname are both
// empty until the cloud provider assigns one. Neither the schema nor the infra-plane
// operator checks the address: the control-plane operator does, when it publishes the
// LoadBalancer's DNS record, and reports one it cannot use in its DNSReady condition.
type LoadBalancerStatus struct {
	// name is the Service's ccluster.nvidia.com/loadbalancer label value.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Name string `json:"name"`

	// ip is the LoadBalancer's IP address: the first IP the Service reports.
	// +optional
	// +kubebuilder:validation:MaxLength=45
	IP string `json:"ip,omitempty"`

	// hostname is the LoadBalancer's DNS name, set by cloud providers whose load
	// balancers are addressed by name rather than by IP: the first hostname the Service
	// reports.
	// +optional
	// +kubebuilder:validation:MaxLength=253
	Hostname string `json:"hostname,omitempty"`
}

// CanonicalLoadBalancerIP returns ip in the form a DNS record takes: canonical, with an
// IPv4-mapped IPv6 address written as IPv4. It fails if ip is not an IP address, or has
// a zone.
func CanonicalLoadBalancerIP(ip string) (string, error) {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return "", fmt.Errorf("ip %q is not an IP address", ip)
	}
	if addr.Zone() != "" {
		return "", fmt.Errorf("ip %q has a zone", ip)
	}
	return addr.Unmap().String(), nil
}

// ValidateLoadBalancerHostname returns why hostname cannot be a CNAME target, a lowercase
// DNS name that is not an IP address, or nil. It is the rule Kubernetes
// applies to a Service's load-balancer hostname.
func ValidateLoadBalancerHostname(hostname string) error {
	if _, err := netip.ParseAddr(hostname); err == nil {
		return fmt.Errorf("hostname %q is an IP address", hostname)
	}
	if errs := validation.IsDNS1123Subdomain(hostname); len(errs) > 0 {
		return fmt.Errorf("hostname %q is not a DNS name: %s", hostname, strings.Join(errs, ", "))
	}
	return nil
}

// Canonical returns lb with its address in the form a DNS record takes, or why it cannot
// be: CanonicalLoadBalancerIP and ValidateLoadBalancerHostname applied to whichever is set.
func (lb LoadBalancerStatus) Canonical() (LoadBalancerStatus, error) {
	if lb.IP != "" {
		ip, err := CanonicalLoadBalancerIP(lb.IP)
		if err != nil {
			return lb, err
		}
		lb.IP = ip
	}
	if lb.Hostname != "" {
		if err := ValidateLoadBalancerHostname(lb.Hostname); err != nil {
			return lb, err
		}
	}
	return lb, nil
}

// The bounds the schema puts on a LoadBalancerStatus, as its markers state them.
const (
	loadBalancerNameMaxLength     = 63
	loadBalancerIPMaxLength       = 45
	loadBalancerHostnameMaxLength = 253
)

// SchemaError returns why the CRD schema rejects lb, or nil: its name must be 1 to 63
// characters, its ip at most 45 and its hostname at most 253, as the markers on
// LoadBalancerStatus say. It does not judge whether the address is valid; Canonical does.
func (lb LoadBalancerStatus) SchemaError() error {
	switch {
	case lb.Name == "" || len(lb.Name) > loadBalancerNameMaxLength:
		return fmt.Errorf("name must be 1 to %d characters", loadBalancerNameMaxLength)
	case len(lb.IP) > loadBalancerIPMaxLength:
		return fmt.Errorf("ip is longer than %d characters", loadBalancerIPMaxLength)
	case len(lb.Hostname) > loadBalancerHostnameMaxLength:
		return fmt.Errorf("hostname is longer than %d characters", loadBalancerHostnameMaxLength)
	}
	return nil
}

// AdmitLoadBalancers returns the entries of lbs that the schema of status.loadBalancers
// accepts, in their order, and describes each entry it leaves out: one SchemaError
// rejects, a name already listed, since the list is a map keyed on name and the first
// entry for a name is kept, and every entry past MaxLoadBalancers.
//
// The infra-plane operator writes only lists it accepts. The control-plane operator
// applies it to what an infra-plane cluster reports before copying that into
// CCLInfraPlane status.clusterConfig, which shares this schema: the infra-plane cluster
// may run an older CRD and operator, or have its status written by hand, and a single
// entry the schema rejects would fail the whole CCLInfraPlane status write.
func AdmitLoadBalancers(lbs []LoadBalancerStatus) (admitted []LoadBalancerStatus, rejected []string) {
	seen := make(map[string]bool, len(lbs))
	for _, lb := range lbs {
		switch err := lb.SchemaError(); {
		case err != nil:
			rejected = append(rejected, fmt.Sprintf("%q: %v", lb.Name, err))
		case seen[lb.Name]:
			rejected = append(rejected, fmt.Sprintf("%q: listed more than once", lb.Name))
		case len(admitted) == MaxLoadBalancers:
			rejected = append(rejected, fmt.Sprintf("%q: past the limit of %d LoadBalancers", lb.Name, MaxLoadBalancers))
		default:
			seen[lb.Name] = true
			admitted = append(admitted, lb)
		}
	}
	return admitted, rejected
}

// LoadBalancer returns the reported LoadBalancer with the given name, or nil if there is
// none.
func (s *CCLClusterConfigStatus) LoadBalancer(name string) *LoadBalancerStatus {
	for i := range s.LoadBalancers {
		if s.LoadBalancers[i].Name == name {
			return &s.LoadBalancers[i]
		}
	}
	return nil
}

// +genclient
// +genclient:nonNamespaced
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="Verified",type=string,JSONPath=`.status.conditions[?(@.type=="Verified")].status`
// +kubebuilder:printcolumn:name="Domain",type=string,JSONPath=`.spec.domain`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// +kubebuilder:validation:XValidation:rule="self.metadata.name == 'cluster'",message="CCLClusterConfig is a singleton and must be named \"cluster\""

// CCLClusterConfig is the Schema for the cclclusterconfigs API.
//
// It describes the cluster the infra-plane operator runs in, and it is that operator's
// only input: the operator verifies every catalogs/cluster_base component against it and
// reports the outcome in status. It is cluster-scoped and there is exactly one, named
// "cluster".
type CCLClusterConfig struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of CCLClusterConfig
	// +required
	Spec CCLClusterConfigSpec `json:"spec"`

	// status defines the observed state of CCLClusterConfig
	// +optional
	Status CCLClusterConfigStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// CCLClusterConfigList contains a list of CCLClusterConfig
type CCLClusterConfigList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []CCLClusterConfig `json:"items"`
}
