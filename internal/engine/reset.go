// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package engine

import (
	"fmt"

	"github.com/dasehe/pfc/internal/config"
)

// FactoryReset returns the installation to the state of a new one: the
// motherboard controls the fans and nothing configured is kept, except the
// address the server listens on. The only account is the default one.
func (e *Engine) FactoryReset() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if (e.autoSetup != nil && e.autoSetup.Active) || (e.calibrate != nil && e.calibrate.Active) || (e.loadTest != nil && e.loadTest.Active) || (e.influence != nil && e.influence.Active) {
		return fmt.Errorf("%w: stop the running setup or calibration first", config.ErrInvalid)
	}
	next := config.DefaultConfig()
	next.Server.ListenAddr = e.cfg.Server.ListenAddr
	next.Curves = []config.CurveConfig{}
	for _, f := range e.cfg.Fans {
		_ = e.hw.RestoreBIOS(f.Driver, f.DevicePath, f.PWMChannel)
	}
	_ = e.hw.RestoreAll()
	if err := config.Save(e.cfgPath, next); err != nil {
		return err
	}
	e.cfg = next
	e.fanState = map[string]*fanRuntimeState{}
	e.vms = map[string]VMTelemetry{}
	e.influence = nil
	e.identify, e.autoSetup, e.calibrate, e.loadTest, e.relief, e.floors = nil, nil, nil, nil, false, nil
	if e.alerts != nil {
		e.alerts.Reset()
		e.seenVMs = map[string]bool{}
	}
	if e.sessions != nil {
		e.sessions.Clear()
	}
	if e.history != nil {
		e.history.Clear()
	}
	return nil
}
