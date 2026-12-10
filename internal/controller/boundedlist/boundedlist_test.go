/*
SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
SPDX-License-Identifier: Apache-2.0
*/

package boundedlist

import (
	"fmt"
	"strings"
	"testing"
)

func items(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("i%02d", i)
	}
	return out
}

func TestJoin(t *testing.T) {
	for _, tt := range []struct {
		name  string
		items []string
		want  string
	}{
		{name: "none", items: nil, want: ""},
		{name: "one", items: items(1), want: "i00"},
		{name: "exactly the limit", items: items(Limit), want: strings.Join(items(Limit), ", ")},
		{name: "one past the limit", items: items(Limit + 1), want: strings.Join(items(Limit), ", ") + ", and 1 more"},
		{name: "many past the limit", items: items(300), want: strings.Join(items(Limit), ", ") + ", and 290 more"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := Join(tt.items, ", "); got != tt.want {
				t.Errorf("Join() = %q, want %q", got, tt.want)
			}
		})
	}
}
