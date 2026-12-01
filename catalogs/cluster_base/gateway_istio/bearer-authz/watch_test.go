/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package main

import (
	"context"
	"slices"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/watch"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/cache"

	gatewayv1 "github.com/NVIDIA/ccluster/internal/api/gatewayapi/v1"
)

// TestInformers drives the index through the informers with fake clients: the initial
// list, then rotation, a second namespace's claim, deletions and a new serving namespace
// as watch events.
func TestInformers(t *testing.T) {
	ctx := t.Context()

	kube := kubefake.NewClientset(tokenSecret("tenant-a", "echo-bearer-token", testHost, "old"))
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{listenerSets: "ListenerSetList"},
		toUnstructured(t, acceptedListenerSet("tenant-a", "echo", testHost)))
	// An informer lists, then watches. Wait for both watches so that no change made
	// below falls between the two and is lost.
	watching := make(chan struct{}, 2)
	kube.PrependWatchReactor("secrets", startedWatch(kube.Tracker(), watching))
	dyn.PrependWatchReactor("listenersets", startedWatch(dyn.Tracker(), watching))

	tokens := newTokenIndex()
	synced, err := startInformers(ctx, tokens, kube, dyn)
	if err != nil {
		t.Fatal(err)
	}
	if !cache.WaitForCacheSync(ctx.Done(), synced...) {
		t.Fatal("informers did not sync")
	}
	tokens.markSynced(ctx)
	for range 2 {
		<-watching
	}
	assertAccepts(t, tokens, map[string]bool{"old": true, "new": false})

	secrets := kube.CoreV1().Secrets("tenant-a")
	if _, err := secrets.Update(ctx, tokenSecret("tenant-a", "echo-bearer-token", testHost, "new"),
		metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "rotated token accepted", func() bool {
		p := tokens.policyFor(testHost)
		return p.accepts("new") && !p.accepts("old")
	})

	// tenant-b's claim changes nothing visible, so a later rotation on the same informer
	// marks when it has been handled: the informer delivers events in order.
	if _, err := kube.CoreV1().Secrets("tenant-b").Create(ctx,
		tokenSecret("tenant-b", "echo-bearer-token", testHost, "token-b"), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := secrets.Update(ctx, tokenSecret("tenant-a", "echo-bearer-token", testHost, "newer"),
		metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "rotation after the second namespace's claim accepted", func() bool {
		return tokens.policyFor(testHost).accepts("newer")
	})
	assertAccepts(t, tokens, map[string]bool{"newer": true, "token-b": false})

	if err := secrets.Delete(ctx, "echo-bearer-token", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "deleted Secret's token refused", func() bool {
		return !tokens.policyFor(testHost).accepts("newer")
	})

	// tenant-a stops serving the host and tenant-b starts, so tenant-b's Secret now sets
	// the token.
	if err := dyn.Resource(listenerSets).Namespace("tenant-a").Delete(ctx, "echo", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := dyn.Resource(listenerSets).Namespace("tenant-b").Create(ctx,
		toUnstructured(t, acceptedListenerSet("tenant-b", "echo", testHost)), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "new serving namespace's token accepted", func() bool {
		return tokens.policyFor(testHost).accepts("token-b")
	})
}

// TestListenerSetOfTwice covers client-go's watch-list path, which the fake clients do not
// take: it passes the initial list through the transform twice.
func TestListenerSetOfTwice(t *testing.T) {
	once, err := listenerSetOf(toUnstructured(t, acceptedListenerSet("tenant-a", "echo", testHost)))
	if err != nil {
		t.Fatal(err)
	}
	twice, err := listenerSetOf(once)
	if err != nil {
		t.Fatal(err)
	}
	ls, ok := twice.(*gatewayv1.ListenerSet)
	if !ok || twice != once {
		t.Fatalf("second transform = %T, want the converted ListenerSet unchanged", twice)
	}
	if got := servedHosts(ls); !slices.Equal(got, []string{testHost}) {
		t.Errorf("servedHosts() = %v, want [%s]", got, testHost)
	}
}

// startedWatch returns a watch reactor that serves the tracker's watch and reports its
// start on started.
func startedWatch(tracker clienttesting.ObjectTracker, started chan<- struct{}) clienttesting.WatchReactionFunc {
	return func(action clienttesting.Action) (bool, watch.Interface, error) {
		w, err := tracker.Watch(action.GetResource(), action.GetNamespace())
		if err != nil {
			return false, nil, err
		}
		started <- struct{}{}
		return true, w, nil
	}
}

func eventually(t *testing.T, what string, condition func() bool) {
	t.Helper()
	err := wait.PollUntilContextTimeout(t.Context(), 10*time.Millisecond, 5*time.Second, true,
		func(context.Context) (bool, error) { return condition(), nil })
	if err != nil {
		t.Fatalf("timed out waiting until %s", what)
	}
}

func toUnstructured(t *testing.T, ls runtime.Object) *unstructured.Unstructured {
	t.Helper()
	content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(ls)
	if err != nil {
		t.Fatal(err)
	}
	u := &unstructured.Unstructured{Object: content}
	u.SetAPIVersion("gateway.networking.k8s.io/v1")
	u.SetKind("ListenerSet")
	return u
}
