// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

//go:build windows

package telemetry

import (
	"fmt"
	"unsafe"
)

// Overdrive8 (RDNA and later) fan curve through ADL2. Unlike ADLX it works
// from a service in session 0 with nobody signed in.
var (
	adl2OD8InitGet = adlDLL.NewProc("ADL2_Overdrive8_Init_Setting_Get")
)

const (
	od8MaxSettings = 96
	od8ZeroRPM     = 15
	od8CurveTemp1  = 19 // temperature/speed pairs follow: 19/20 .. 27/28
	od8CurvePoints = 5

	// The top curve point stays at full speed so the card protects itself
	// even if nobody is left to change the setting.
	od8SafetyTempC = 90
)

type od8Range struct{ ID, Min, Max, Default int32 }

type od8Init struct {
	Count, Caps int32
	Table       [od8MaxSettings]od8Range
}

type od8Current struct {
	Count int32
	Vals  [od8MaxSettings]int32
}

type od8Single struct{ Value, Requested, Reset int32 }

type od8Set struct {
	Count int32
	Table [od8MaxSettings]od8Single
}

// od8Adapter finds the first adapter exposing a fan curve.
func od8Adapter(ctx uintptr, adapters int32) (int32, od8Init, bool) {
	if adl2OD8InitGet.Find() != nil || adl2OD8CurGet.Find() != nil || adl2OD8Set.Find() != nil {
		return 0, od8Init{}, false
	}
	for i := int32(0); i < adapters; i++ {
		info := od8Init{Count: od8MaxSettings}
		r, _, _ := adl2OD8InitGet.Call(ctx, uintptr(i), uintptr(unsafe.Pointer(&info)))
		if r == 0 && info.Table[od8CurveTemp1+1].Max > 0 {
			return i, info, true
		}
	}
	return 0, od8Init{}, false
}

// od8CurveFor builds the settings for a fixed duty. All five points must be
// sent: the driver ignores a partial curve.
func od8CurveFor(info od8Init, pct int) od8Set {
	set := od8Set{Count: info.Count}
	put := func(id int, v int32) {
		set.Table[id] = od8Single{Value: min(max(v, info.Table[id].Min), info.Table[id].Max), Requested: 1}
	}
	put(od8ZeroRPM, 0)
	for k, temp := range [od8CurvePoints]int32{25, 40, 55, 75, od8SafetyTempC} {
		speed := int32(pct)
		if k == od8CurvePoints-1 {
			speed = 100
		}
		put(od8CurveTemp1+2*k, temp)
		put(od8CurveTemp1+2*k+1, speed)
	}
	return set
}

func od8Apply(ctx uintptr, adapter int32, info od8Init, mode string, pct int) error {
	var set od8Set
	if mode == "auto" {
		set.Count = info.Count
		for id := od8ZeroRPM; id < od8CurveTemp1+2*od8CurvePoints; id++ {
			if id == od8ZeroRPM || id >= od8CurveTemp1 {
				set.Table[id] = od8Single{Requested: 1, Reset: 1}
			}
		}
	} else {
		set = od8CurveFor(info, pct)
	}
	out := od8Current{Count: info.Count}
	if r, _, _ := adl2OD8Set.Call(ctx, uintptr(adapter), uintptr(unsafe.Pointer(&set)), uintptr(unsafe.Pointer(&out))); r != 0 {
		return fmt.Errorf("overdrive8 set: error %d", int32(r))
	}
	if mode == "auto" {
		return nil
	}
	// Read back: some drivers accept the call and change nothing.
	now := od8Current{Count: od8MaxSettings}
	if r, _, _ := adl2OD8CurGet.Call(ctx, uintptr(adapter), uintptr(unsafe.Pointer(&now))); r != 0 {
		return fmt.Errorf("overdrive8 read back: error %d", int32(r))
	}
	if got, want := now.Vals[od8CurveTemp1+1], set.Table[od8CurveTemp1+1].Value; got != want {
		return fmt.Errorf("overdrive8 ignored the fan curve (%d%% instead of %d%%)", got, want)
	}
	return nil
}
