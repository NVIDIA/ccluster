/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package remote

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.uber.org/goleak"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	cclusternvidiacomv1alpha1 "github.com/NVIDIA/ccluster/api/ccluster/v1alpha1"
	argocdv1alpha1 "github.com/NVIDIA/ccluster/internal/api/argocd/v1alpha1"
)

// The registry is tested against a real API server: envtest plays the infra-plane
// cluster, reached through a credentials Secret with no server, which means the
// operator's own cluster.
var (
	testConfig *rest.Config
	testScheme = runtime.NewScheme()
	testClient client.Client
)

func TestMain(m *testing.M) {
	utilruntime.Must(clientgoscheme.AddToScheme(testScheme))
	utilruntime.Must(cclusternvidiacomv1alpha1.AddToScheme(testScheme))

	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
	}
	// As in the controller suites: outside make, use the binaries make setup-envtest put
	// in bin/k8s.
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		if entries, err := os.ReadDir(filepath.Join("..", "..", "bin", "k8s")); err == nil {
			for _, entry := range entries {
				if entry.IsDir() {
					env.BinaryAssetsDirectory = filepath.Join("..", "..", "bin", "k8s", entry.Name())
					break
				}
			}
		}
	}

	var err error
	if testConfig, err = env.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "starting envtest:", err)
		os.Exit(1)
	}
	if testClient, err = client.New(testConfig, client.Options{Scheme: testScheme}); err != nil {
		fmt.Fprintln(os.Stderr, "creating client:", err)
		os.Exit(1)
	}

	code := m.Run()
	if err := env.Stop(); err != nil {
		fmt.Fprintln(os.Stderr, "stopping envtest:", err)
	}
	os.Exit(code)
}

type testQueue = workqueue.TypedRateLimitingInterface[reconcile.Request]

// newRegistry returns a Registry on envtest, connected to a fresh queue, and stops its watches when the test ends.
func newRegistry(t *testing.T) (*Registry, testQueue) {
	t.Helper()

	registry := NewRegistry(testConfig)
	queue := workqueue.NewTypedRateLimitingQueue(
		workqueue.DefaultTypedControllerRateLimiter[reconcile.Request]())
	if err := registry.Source().Start(context.Background(), queue); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for plane := range registry.Watched() {
			registry.Stop(plane)
		}
		queue.ShutDown()
	})
	return registry, queue
}

// localSecret is a credentials Secret for the operator's own cluster: envtest.
func localSecret(resourceVersion string) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
		Namespace: teamNamespace, Name: "gpu-a-credentials", UID: "uid-1", ResourceVersion: resourceVersion,
	}}
}

// expectEnqueued waits for plane to be the next request on queue.
func expectEnqueued(t *testing.T, queue testQueue, plane types.NamespacedName) {
	t.Helper()
	expectEnqueuedWithin(t, queue, plane, 10*time.Second)
}

// expectEnqueuedWithin is expectEnqueued with its own deadline.
func expectEnqueuedWithin(t *testing.T, queue testQueue, plane types.NamespacedName, timeout time.Duration) {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for queue.Len() == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%s was not enqueued", plane)
		}
		time.Sleep(10 * time.Millisecond)
	}
	request, _ := queue.Get()
	queue.Done(request)
	queue.Forget(request)
	if request.NamespacedName != plane {
		t.Fatalf("enqueued %s, want %s", request.NamespacedName, plane)
	}
}

// drain empties queue of whatever arrived within a short settling time.
func drain(queue testQueue) {
	time.Sleep(200 * time.Millisecond)
	for queue.Len() > 0 {
		request, _ := queue.Get()
		queue.Done(request)
		queue.Forget(request)
	}
}

// waitFor polls condition until it holds, failing the test after ten seconds.
func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func deleteClusterConfig(t *testing.T) {
	t.Helper()

	err := testClient.Delete(context.Background(), &cclusternvidiacomv1alpha1.CCLClusterConfig{
		ObjectMeta: metav1.ObjectMeta{Name: cclusternvidiacomv1alpha1.CCLClusterConfigName},
	})
	if err != nil && !apierrors.IsNotFound(err) {
		t.Fatal(err)
	}
}

func TestRegistryEnqueuesThePlaneOnEveryChange(t *testing.T) {
	ctx := context.Background()
	registry, queue := newRegistry(t)
	plane := types.NamespacedName{Namespace: teamNamespace, Name: planeName}
	t.Cleanup(func() { deleteClusterConfig(t) })

	registry.Ensure(plane, localSecret("1"))

	config := &cclusternvidiacomv1alpha1.CCLClusterConfig{
		ObjectMeta: metav1.ObjectMeta{Name: cclusternvidiacomv1alpha1.CCLClusterConfigName},
		Spec:       cclusternvidiacomv1alpha1.CCLClusterConfigSpec{Domain: planeDomain},
	}
	if err := testClient.Create(ctx, config); err != nil {
		t.Fatal(err)
	}
	expectEnqueued(t, queue, plane)

	t.Run("status written by the infra-plane operator", func(t *testing.T) {
		drain(queue)
		apimeta.SetStatusCondition(&config.Status.Conditions, metav1.Condition{
			Type:   cclusternvidiacomv1alpha1.CCLClusterConfigConditionVerified,
			Status: metav1.ConditionTrue,
			Reason: cclusternvidiacomv1alpha1.CCLClusterConfigReasonComponentsVerified,
		})
		if err := testClient.Status().Update(ctx, config); err != nil {
			t.Fatal(err)
		}
		expectEnqueued(t, queue, plane)
	})

	t.Run("deletion", func(t *testing.T) {
		drain(queue)
		deleteClusterConfig(t)
		expectEnqueued(t, queue, plane)
	})
}

func TestRegistryEnsureIsIdempotentAndFollowsTheSecret(t *testing.T) {
	ctx := context.Background()
	registry, queue := newRegistry(t)
	plane := types.NamespacedName{Namespace: teamNamespace, Name: planeName}
	t.Cleanup(func() { deleteClusterConfig(t) })
	before := testutil.ToFloat64(activeWatches)

	// A new watch lists the existing CCLClusterConfig and enqueues the plane, so an
	// enqueue after Ensure shows that it started a watch.
	if err := testClient.Create(ctx, &cclusternvidiacomv1alpha1.CCLClusterConfig{
		ObjectMeta: metav1.ObjectMeta{Name: cclusternvidiacomv1alpha1.CCLClusterConfigName},
		Spec:       cclusternvidiacomv1alpha1.CCLClusterConfigSpec{Domain: planeDomain},
	}); err != nil {
		t.Fatal(err)
	}

	registry.Ensure(plane, localSecret("1"))
	expectEnqueued(t, queue, plane)

	registry.Ensure(plane, localSecret("1"))
	drain(queue)
	time.Sleep(time.Second)
	if n := queue.Len(); n != 0 {
		t.Fatalf("Ensure with the same Secret started a new watch: %d requests enqueued", n)
	}

	registry.Ensure(plane, localSecret("2"))
	expectEnqueued(t, queue, plane)
	if got := testutil.ToFloat64(activeWatches) - before; got != 1 {
		t.Fatalf("active watches grew by %v, want 1", got)
	}

	registry.Stop(plane)
	if registry.Watched().Has(plane) {
		t.Fatal("Stop left the watch registered")
	}
	if got := testutil.ToFloat64(activeWatches) - before; got != 0 {
		t.Fatalf("active watches grew by %v after Stop, want 0", got)
	}
	registry.Stop(plane) // a no-op the second time
}

func TestRegistryDropsAWatchThatCannotStart(t *testing.T) {
	registry, _ := newRegistry(t)
	// A cluster that never answers is dropped only once the sync times out.
	registry.syncTimeout = time.Second
	healthy := types.NamespacedName{Namespace: teamNamespace, Name: "healthy"}
	unreachable := types.NamespacedName{Namespace: teamNamespace, Name: "unreachable"}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: teamNamespace, Name: "unreachable-credentials", UID: "uid-2", ResourceVersion: "1"},
		Data: map[string][]byte{
			argocdv1alpha1.ClusterSecretServerKey: []byte("https://127.0.0.1:1"),
			argocdv1alpha1.ClusterSecretConfigKey: []byte(`{"bearerToken":"t"}`),
		},
	}
	registry.Ensure(unreachable, secret)
	registry.Ensure(healthy, localSecret("1"))

	waitFor(t, "the unreachable watch to be dropped", func() bool {
		return !registry.Watched().Has(unreachable)
	})
	if !registry.Watched().Has(healthy) {
		t.Fatal("a failing cluster took down another plane's watch")
	}

	// The next Ensure, from the plane's next reconcile, starts it again.
	registry.Ensure(unreachable, secret)
	if !registry.Watched().Has(unreachable) {
		t.Fatal("Ensure did not restart a dropped watch")
	}
}

// flakyServer stands in for an infra-plane cluster's API server: it proxies to envtest
// until it goes down, then answers every request 503, as a load balancer with no healthy
// API server behind it does.
type flakyServer struct {
	*httptest.Server
	down atomic.Bool
	// lists counts the lists answered 503: the informer lists once on each retry.
	lists atomic.Int32
}

func newFlakyServer(t *testing.T) *flakyServer {
	t.Helper()

	upstream, err := url.Parse(testConfig.Host)
	if err != nil {
		t.Fatal(err)
	}
	transport, err := rest.TransportFor(testConfig)
	if err != nil {
		t.Fatal(err)
	}
	proxy := &httputil.ReverseProxy{
		Rewrite:   func(r *httputil.ProxyRequest) { r.SetURL(upstream) },
		Transport: transport,
		// Watch events are streamed, not buffered.
		FlushInterval: -1,
	}
	s := &flakyServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.down.Load() {
			if r.URL.Query().Get("watch") != "true" {
				s.lists.Add(1)
			}
			http.Error(w, "no API server", http.StatusServiceUnavailable)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	// Going down first, so a watch reopened while the test stops is refused rather than
	// holding Close until envtest ends it.
	t.Cleanup(func() {
		s.goDown()
		s.Close()
	})
	return s
}

// goDown refuses every request from now on and ends the open watch.
func (s *flakyServer) goDown() {
	s.down.Store(true)
	s.CloseClientConnections()
}

func TestRegistryEnqueuesOnceForALostConnection(t *testing.T) {
	ctx := context.Background()
	registry, queue := newRegistry(t)
	plane := types.NamespacedName{Namespace: teamNamespace, Name: planeName}
	t.Cleanup(func() { deleteClusterConfig(t) })

	if err := testClient.Create(ctx, &cclusternvidiacomv1alpha1.CCLClusterConfig{
		ObjectMeta: metav1.ObjectMeta{Name: cclusternvidiacomv1alpha1.CCLClusterConfigName},
		Spec:       cclusternvidiacomv1alpha1.CCLClusterConfigSpec{Domain: planeDomain},
	}); err != nil {
		t.Fatal(err)
	}
	server := newFlakyServer(t)
	registry.Ensure(plane, &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: teamNamespace, Name: "flaky-credentials", UID: "uid-3", ResourceVersion: "1"},
		Data:       map[string][]byte{argocdv1alpha1.ClusterSecretServerKey: []byte(server.URL)},
	})
	expectEnqueued(t, queue, plane)

	server.goDown()
	expectEnqueued(t, queue, plane)

	// Waiting for more retries would grow the informer's backoff past the deadlines below.
	lists := server.lists.Load()
	waitFor(t, "the informer to retry", func() bool { return server.lists.Load() > lists })
	time.Sleep(200 * time.Millisecond)
	if n := queue.Len(); n != 0 {
		t.Fatalf("a retry of the lost watch enqueued the plane again: %d requests", n)
	}

	// The relist after the cluster comes back delivers the object again, and the next
	// lost connection enqueues the plane once more.
	server.down.Store(false)
	expectEnqueued(t, queue, plane)
	server.goDown()
	// The informer's backoff has doubled with each failure, to more than expectEnqueued
	// waits.
	expectEnqueuedWithin(t, queue, plane, 30*time.Second)
}

func TestRegistryStopsAWatchOnAClusterThatHangs(t *testing.T) {
	registry, _ := newRegistry(t)
	plane := types.NamespacedName{Namespace: teamNamespace, Name: "hanging"}

	// Unlike a refused port, a server that accepts the connection and never answers fails
	// nothing: only cancelling the request ends the list.
	var requests, inFlight atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// Counted in flight before it counts as a request, so the waits below never see a
		// request that is not yet in flight.
		inFlight.Add(1)
		defer inFlight.Add(-1)
		requests.Add(1)
		<-r.Context().Done()
	}))
	t.Cleanup(func() {
		server.CloseClientConnections()
		server.Close()
	})
	secret := func(resourceVersion string) *corev1.Secret {
		return &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Namespace: teamNamespace, Name: "hanging-credentials", UID: "uid-4", ResourceVersion: resourceVersion},
			Data:       map[string][]byte{argocdv1alpha1.ClusterSecretServerKey: []byte(server.URL)},
		}
	}

	// Neither replacing the watch nor stopping it waits for the sync timeout.
	registry.Ensure(plane, secret("1"))
	waitFor(t, "the first list to reach the server", func() bool { return requests.Load() >= 1 })
	start := time.Now()
	registry.Ensure(plane, secret("2"))
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("a replacing Ensure took %s on a cluster that hangs", elapsed)
	}

	waitFor(t, "the second list to reach the server", func() bool { return requests.Load() >= 2 })
	start = time.Now()
	registry.Stop(plane)
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("Stop took %s on a cluster that hangs", elapsed)
	}
	// When the reflector lists instead of using a watch list, it can return while its list
	// is still blocked, so Stop returning does not show the requests ended: one the watch's
	// context did not reach would leak its goroutine and connection.
	waitFor(t, "every request to end", func() bool { return inFlight.Load() == 0 })
}

func TestRegistryStartStopsEveryWatchWhenTheManagerStops(t *testing.T) {
	registry, _ := newRegistry(t)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error)
	go func() { stopped <- registry.Start(ctx) }()

	for _, name := range []string{"a", "b"} {
		registry.Ensure(types.NamespacedName{Namespace: teamNamespace, Name: name}, localSecret("1"))
	}
	cancel()
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if n := registry.Watched().Len(); n != 0 {
		t.Fatalf("%d watches survived the manager stopping", n)
	}
}

// Watches come and go with CCLInfraPlanes for the life of the operator, so neither
// starting nor stopping one may leave a goroutine behind.
func TestRegistryLeaksNoGoroutines(t *testing.T) {
	ctx := context.Background()
	ignore := goleak.IgnoreCurrent()
	registry, queue := newRegistry(t)
	plane := types.NamespacedName{Namespace: teamNamespace, Name: planeName}
	t.Cleanup(func() { deleteClusterConfig(t) })

	if err := testClient.Create(ctx, &cclusternvidiacomv1alpha1.CCLClusterConfig{
		ObjectMeta: metav1.ObjectMeta{Name: cclusternvidiacomv1alpha1.CCLClusterConfigName},
		Spec:       cclusternvidiacomv1alpha1.CCLClusterConfigSpec{Domain: planeDomain},
	}); err != nil {
		t.Fatal(err)
	}

	for i := range 5 {
		registry.Ensure(plane, localSecret(fmt.Sprint(i)))
		// The add event for the existing object proves the watch synced.
		expectEnqueued(t, queue, plane)
		if i%2 == 1 {
			registry.Stop(plane)
		}
	}
	registry.Stop(plane)

	goleak.VerifyNone(t, ignore,
		// Pooled keep-alive connections to envtest, closed by the transport on its own
		// idle timeout; client-go shares transports between configs.
		goleak.IgnoreTopFunction("net/http.(*persistConn).readLoop"),
		goleak.IgnoreTopFunction("net/http.(*persistConn).writeLoop"),
		goleak.IgnoreAnyFunction("k8s.io/client-go/util/workqueue.(*Typed[...]).updateUnfinishedWorkLoop"),
		goleak.IgnoreAnyFunction("k8s.io/client-go/util/workqueue.(*delayingType[...]).waitingLoop"),
	)
}
