/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/tools/cache"

	gatewayv1 "github.com/NVIDIA/ccluster/internal/api/gatewayapi/v1"
)

// The bearer token Secret contract with the deployment charts.
const (
	// tokenLabel selects the Secrets the service watches. Its value is "true".
	tokenLabel = "ccluster.nvidia.com/bearer-token"
	// hostAnnotation names the host whose requests must carry the token.
	hostAnnotation = "ccluster.nvidia.com/host"
	// tokenKey is the data key holding the token, without the "Bearer " prefix.
	tokenKey = "token"
)

// sharedGateway is the Gateway whose ListenerSets show which namespace serves a host. The
// gateway_istio chart creates it, and the deployment charts attach to it by this name.
var sharedGateway = cache.NewObjectName("gateway-system", "ccl-gateway")

// httpsPort is the port of the deployment charts' HTTPS listeners. Only listeners on it
// show which namespace owns a host; see servedHosts.
const httpsPort = 443

// tokenClaim is what one bearer token Secret asks for: requests to host must carry the
// token whose SHA-256 digest is digest.
type tokenClaim struct {
	// host is the normalized host annotation. Empty when the annotation is missing or
	// is not a hostname.
	host string
	// digest is the SHA-256 digest of the token. The index keeps only the digest, so the
	// comparison runs over fixed-length values and leaks no token length.
	digest [sha256.Size]byte
	// validToken is false when the token is missing, empty or contains whitespace. No
	// Authorization header can carry such a token.
	validToken bool
}

// hostPolicy is what a request to one host needs.
type hostPolicy struct {
	// secret is the Secret whose token the host requires.
	secret cache.ObjectName
	digest [sha256.Size]byte
	// denial, when set, is why every request to the host is refused.
	denial string
}

// unservedPolicy is the policy of a host no ListenerSet serves on httpsPort. Every
// deployment must set a token, so every request to such a host is denied.
var unservedPolicy = hostPolicy{
	denial: "no ListenerSet on the Gateway serves the host on port " + strconv.Itoa(httpsPort),
}

// policyIn returns a normalized host's policy in policyByHost, or unservedPolicy.
func policyIn(policyByHost map[string]hostPolicy, host string) hostPolicy {
	if p, ok := policyByHost[host]; ok {
		return p
	}
	return unservedPolicy
}

// accepts reports whether token is the one the host requires. A denied host has a zero
// digest, which no token hashes to.
func (p hostPolicy) accepts(token string) bool {
	digest := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(digest[:], p.digest[:]) == 1
}

// tokenIndex holds the bearer token Secrets and ListenerSets the informers deliver, and
// the per-host policies built from them. Writes come from the informers' handlers; reads
// come from every check request and take no lock.
type tokenIndex struct {
	mu            sync.Mutex
	claimBySecret map[cache.ObjectName]tokenClaim
	// hostsByListenerSet holds the hosts each ListenerSet's accepted listeners serve on the
	// shared Gateway.
	hostsByListenerSet map[cache.ObjectName][]string
	// ignoreReasonBySecret holds why hostPolicies dropped each claim. It is kept only to
	// log a change once.
	ignoreReasonBySecret map[cache.ObjectName]string

	// synced is set once both informers have delivered their initial lists. Until then no
	// policy is built, so every host is denied, and the pod is not ready.
	synced atomic.Bool

	// policyByHost maps a normalized host to its policy. A host absent from it gets
	// unservedPolicy. A stored map is never modified, so readers need no lock.
	policyByHost atomic.Pointer[map[string]hostPolicy]
}

func newTokenIndex() *tokenIndex {
	idx := &tokenIndex{
		claimBySecret:        map[cache.ObjectName]tokenClaim{},
		hostsByListenerSet:   map[cache.ObjectName][]string{},
		ignoreReasonBySecret: map[cache.ObjectName]string{},
	}
	idx.policyByHost.Store(&map[string]hostPolicy{})
	return idx
}

// policyFor returns the policy for a normalized host.
func (idx *tokenIndex) policyFor(host string) hostPolicy {
	return policyIn(*idx.policyByHost.Load(), host)
}

func (idx *tokenIndex) setSecret(ctx context.Context, secret *corev1.Secret) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.claimBySecret[cache.MetaObjectToName(secret)] = tokenClaimOf(secret)
	idx.publishIfSynced(ctx)
}

func (idx *tokenIndex) removeSecret(ctx context.Context, name cache.ObjectName) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	delete(idx.claimBySecret, name)
	idx.publishIfSynced(ctx)
}

func (idx *tokenIndex) setListenerSet(ctx context.Context, ls *gatewayv1.ListenerSet) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.hostsByListenerSet[cache.MetaObjectToName(ls)] = servedHosts(ls)
	idx.publishIfSynced(ctx)
}

func (idx *tokenIndex) removeListenerSet(ctx context.Context, name cache.ObjectName) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	delete(idx.hostsByListenerSet, name)
	idx.publishIfSynced(ctx)
}

// markSynced builds and logs every policy, then lets checks through. The caller runs it
// once the informers have synced.
func (idx *tokenIndex) markSynced(ctx context.Context) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.publish(ctx)
	idx.synced.Store(true)
}

// publishIfSynced republishes the policies after a change. Before markSynced it does
// nothing: rebuilding for each object of the initial lists would cost O(n²).
func (idx *tokenIndex) publishIfSynced(ctx context.Context) {
	if idx.synced.Load() {
		idx.publish(ctx)
	}
}

// publish recomputes every host's policy, logs what changed and stores the result. The
// caller holds idx.mu. Rebuilding everything is O(Secrets + ListenerSets), which is cheap
// at the scale of one cluster's deployments and keeps the rule in one pure function.
func (idx *tokenIndex) publish(ctx context.Context) {
	policyByHost, ignoreReasonBySecret := hostPolicies(idx.claimBySecret, idx.hostsByListenerSet)
	logPolicyChanges(ctx, *idx.policyByHost.Load(), policyByHost)
	logIgnoredChanges(ctx, idx.ignoreReasonBySecret, ignoreReasonBySecret)
	idx.ignoreReasonBySecret = ignoreReasonBySecret
	idx.policyByHost.Store(&policyByHost)
}

// hostPolicies applies the ownership rule: a Secret sets the token of the host it names
// only when its namespace is the one namespace whose listener for that host on httpsPort
// the Gateway accepted. A served host without a valid token is denied, and an unserved
// host is left out to get unservedPolicy.
func hostPolicies(
	claimBySecret map[cache.ObjectName]tokenClaim,
	hostsByListenerSet map[cache.ObjectName][]string,
) (map[string]hostPolicy, map[cache.ObjectName]string) {
	namespacesByHost := map[string]sets.Set[string]{}
	for listenerSet, hosts := range hostsByListenerSet {
		for _, host := range hosts {
			if namespacesByHost[host] == nil {
				namespacesByHost[host] = sets.New[string]()
			}
			namespacesByHost[host].Insert(listenerSet.Namespace)
		}
	}

	ignoreReasonBySecret := map[cache.ObjectName]string{}
	secretsByHost := map[string][]cache.ObjectName{}
	for secret, claim := range claimBySecret {
		if claim.host == "" {
			ignoreReasonBySecret[secret] = "missing or invalid " + hostAnnotation + " annotation"
			continue
		}
		secretsByHost[claim.host] = append(secretsByHost[claim.host], secret)
	}

	// A claim on a host no ListenerSet serves cannot be checked yet, as before the host's
	// certificate is issued.
	for host, secrets := range secretsByHost {
		if namespacesByHost[host].Len() == 0 {
			for _, secret := range secrets {
				ignoreReasonBySecret[secret] = unservedPolicy.denial
			}
		}
	}

	policyByHost := map[string]hostPolicy{}
	for host, namespaces := range namespacesByHost {
		if namespaces.Len() > 1 {
			// istiod accepts one listener per hostname on httpsPort, but it writes each
			// ListenerSet's status on its own. While a host moves from one namespace's
			// listener to another's, both can look accepted.
			policyByHost[host] = hostPolicy{denial: "ListenerSets in namespaces " +
				strings.Join(sets.List(namespaces), ", ") + " serve the host"}
			continue
		}

		// Secrets from other namespaces have no say over the owner's host.
		owner := namespaces.UnsortedList()[0]
		var ownerSecrets []cache.ObjectName
		for _, secret := range secretsByHost[host] {
			if secret.Namespace == owner {
				ownerSecrets = append(ownerSecrets, secret)
			} else {
				ignoreReasonBySecret[secret] = "namespace " + owner + " serves the host"
			}
		}
		switch len(ownerSecrets) {
		case 0:
			policyByHost[host] = hostPolicy{denial: "no bearer token Secret in namespace " + owner + " names the host"}
		case 1:
			if claim := claimBySecret[ownerSecrets[0]]; claim.validToken {
				policyByHost[host] = hostPolicy{secret: ownerSecrets[0], digest: claim.digest}
			} else {
				policyByHost[host] = hostPolicy{
					secret: ownerSecrets[0],
					denial: "Secret data key " + tokenKey + " is missing, empty or contains whitespace",
				}
			}
		default:
			// Picking one of the tokens would be a guess.
			policyByHost[host] = hostPolicy{denial: "several Secrets in namespace " + owner + " name the host"}
		}
	}
	return policyByHost, ignoreReasonBySecret
}

func tokenClaimOf(secret *corev1.Secret) tokenClaim {
	var claim tokenClaim
	if host := normalizeHost(secret.Annotations[hostAnnotation]); exactHostname(host) {
		claim.host = host
	}
	token := secret.Data[tokenKey]
	claim.validToken = len(token) > 0 && !bytes.ContainsAny(token, " \t\r\n")
	if claim.validToken {
		claim.digest = sha256.Sum256(token)
	}
	return claim
}

// servedHosts returns the normalized hostnames of a ListenerSet's listeners on httpsPort
// that the shared Gateway accepted for the ListenerSet's current generation, as an older
// status may describe a hostname the listener no longer has. Listeners on other ports do
// not count; see DESIGN.md §8, "Per-port bearer tokens".
func servedHosts(ls *gatewayv1.ListenerSet) []string {
	if !attachesToSharedGateway(ls) || !acceptedAt(ls.Status.Conditions, ls.Generation) {
		return nil
	}
	statuses := map[string][]metav1.Condition{}
	for _, s := range ls.Status.Listeners {
		statuses[s.Name] = s.Conditions
	}
	var hosts []string
	for _, l := range ls.Spec.Listeners {
		if l.Hostname == nil || l.Port != httpsPort {
			continue
		}
		host := normalizeHost(*l.Hostname)
		conditions := statuses[l.Name]
		if !exactHostname(host) ||
			!acceptedAt(conditions, ls.Generation) ||
			meta.IsStatusConditionTrue(conditions, gatewayv1.ListenerConditionConflicted) {
			continue
		}
		hosts = append(hosts, host)
	}
	return hosts
}

// attachesToSharedGateway reports whether a ListenerSet's parentRef names sharedGateway.
// The CRD defaults group and kind; namespace defaults to the ListenerSet's own.
func attachesToSharedGateway(ls *gatewayv1.ListenerSet) bool {
	ref := ls.Spec.ParentRef
	namespace := ls.Namespace
	if ref.Namespace != nil {
		namespace = *ref.Namespace
	}
	return ref.Group == gatewayv1.GroupVersion.Group && ref.Kind == gatewayv1.GatewayKind &&
		cache.NewObjectName(namespace, ref.Name) == sharedGateway
}

// acceptedAt reports whether conditions hold Accepted=True, set for generation.
func acceptedAt(conditions []metav1.Condition, generation int64) bool {
	c := meta.FindStatusCondition(conditions, gatewayv1.ConditionAccepted)
	return c != nil && c.Status == metav1.ConditionTrue && c.ObservedGeneration == generation
}

// exactHostname reports whether a normalized host is a DNS name without a wildcard.
func exactHostname(host string) bool {
	return len(validation.IsDNS1123Subdomain(host)) == 0
}

func logPolicyChanges(ctx context.Context, before, after map[string]hostPolicy) {
	log := logr.FromContextOrDiscard(ctx)
	for host := range sets.KeySet(before).Union(sets.KeySet(after)) {
		old, p := policyIn(before, host), policyIn(after, host)
		switch {
		case old == p:
		case p.denial != "":
			keysAndValues := []any{"host", host, "reason", p.denial}
			// Only a Secret with an invalid token names one; other denials have none.
			if p.secret != (cache.ObjectName{}) {
				keysAndValues = append(keysAndValues, "secret", p.secret.String())
			}
			log.Info("Denied every request to host", keysAndValues...)
		case old.secret == p.secret && old.denial == "":
			log.Info("Rotated bearer token from Secret", "host", host, "secret", p.secret.String())
		default:
			log.Info("Required bearer token from Secret", "host", host, "secret", p.secret.String())
		}
	}
}

func logIgnoredChanges(ctx context.Context, before, after map[cache.ObjectName]string) {
	log := logr.FromContextOrDiscard(ctx)
	for name, reason := range after {
		if before[name] != reason {
			log.Info("Ignored bearer token Secret", "secret", name.String(), "reason", reason)
		}
	}
}
