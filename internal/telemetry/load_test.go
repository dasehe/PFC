// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package telemetry

import "testing"

func TestProcessorAndCardLoad(t *testing.T) {
	var m CPUMeter
	if m.since(100, 1000) != nil {
		t.Fatal("a first reading says nothing")
	}
	if v := m.since(175, 1100); v == nil || *v != 75 {
		t.Fatalf("%v", v)
	}
	if load, w := smiLoad([]string{" 97", " 168.40"}); load == nil || *load != 97 || w != 168.4 {
		t.Fatal(load, w)
	}
	if load, w := smiLoad([]string{"[N/A]", "[N/A]"}); load != nil || w != 0 {
		t.Fatal(load, w)
	}
}
