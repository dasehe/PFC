// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

//go:build !windows

package updater

// RestartSelf is a no-op on Linux because systemd Restart=always restarts on exit.
func RestartSelf() {}
