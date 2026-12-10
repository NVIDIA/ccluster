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

// Limit is how many items Join lists before it summarizes the rest. With the longest
// items the operators list, a LoadBalancer's IsDNS1123Label error at about 250 characters,
// ten keep a message to a few thousand characters.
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
