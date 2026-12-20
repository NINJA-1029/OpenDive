//go:build !windows

package main

func claimInstance() (func(), error) { return func() {}, nil }
func startTray(*service) bool        { return false }
func trayStartup() bool              { return false }
func setTrayStartup(on bool) error {
	if on {
		return unavailable
	}
	return nil
}
