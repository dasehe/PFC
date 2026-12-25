// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package pve

import (
	"context"
	"errors"
	"testing"
)

func TestStatesFromQmAndPct(t *testing.T) {
	w := New()
	w.run = func(_ context.Context, name string, _ ...string) ([]byte, error) {
		switch name {
		case "qm":
			return []byte("      VMID NAME                 STATUS     MEM(MiB)\n       100 vDSH                 running    32768\n       101 vZ                   stopped    8192\n"), nil
		case "pct":
			return []byte("VMID       Status     Lock         Name\n206        running                 vAI6\n"), nil
		}
		return nil, errors.New("no")
	}
	w.refresh(context.Background())
	for name, want := range map[string][2]bool{"vdsh": {true, true}, "vZ": {false, true}, "vAI6": {true, true}, "other": {false, false}} {
		if r, k := w.State(name); r != want[0] || k != want[1] {
			t.Fatalf("%s: %v %v", name, r, k)
		}
	}
}
