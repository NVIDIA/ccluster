/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

// Package boundedlist joins lists for condition messages so that a message stays well
// within the 32768 characters metav1.Condition allows, however many items there are. A
// status write with a longer message is rejected whole, so nothing in that status would
// update again.
package boundedlist

import (
	"fmt"
	"strings"
)

// Limit is how many items Join lists before it summarizes the rest. With every field at
// its limit, ten keep the longest DNSReady message to about 17,500 characters and the
// longest Verified message to about 19,200 (TestDNSReadyMessageBounded in
// internal/controller/cp, TestVerifiedMessageBounded in internal/controller/ip).
const Limit = 10

// Join joins the first Limit items with sep, then adds "and N more" for the rest. The
// caller keeps the full list for its logs, or, for DNS records, in the object that holds
// them.
func Join(items []string, sep string) string {
	if len(items) <= Limit {
		return strings.Join(items, sep)
	}
	return strings.Join(items[:Limit], sep) + fmt.Sprintf("%sand %d more", sep, len(items)-Limit)
}
