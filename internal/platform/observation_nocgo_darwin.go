//go:build darwin && !cgo

package platform

import "context"

const hidObservation = false

func inputMonitoring() bool { return false }

func observable(string) bool                                   { return false }
func keyboardUsageSet(string) ([256]bool, error)               { return [256]bool{}, unsupported() }
func waitForDesktopKey(context.Context, string, KeyCode) error { return unsupported() }
