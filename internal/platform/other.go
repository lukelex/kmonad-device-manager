//go:build !linux && !darwin && !windows

package platform

import "runtime"

// defaultSystem identifies unsupported targets without presenting a simulated
// platform backend.
type defaultSystem struct{ unsupportedSystem }

func (defaultSystem) KMonadForms() KMonadForms { return KMonadForms{} }

func (defaultSystem) EnsurePrivateDirectory(string) error { return unsupported() }

func (defaultSystem) Platform() string { return runtime.GOOS }
func (defaultSystem) Backend() string  { return "unsupported" }
