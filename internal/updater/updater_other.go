//go:build !windows

package updater

// RestartSelf is a no-op on Linux because systemd Restart=always restarts on exit.
func RestartSelf() {}
