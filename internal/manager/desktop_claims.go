package manager

import "time"

// Only distinct exact bindings can coexist. Product grabs include future
// hotplugs, so an inventory snapshot cannot prove they are disjoint.
func desktopOverlap(a, b string) bool {
	forms := host.KMonadForms()
	return a == b || !forms.IsBinding(a) || !forms.IsBinding(b)
}

type desktopClaims struct {
	wanted, running, established map[string]string
}

func (m *manager) desktopClaims(paths []string, deadline time.Time) desktopClaims {
	c := desktopClaims{wanted: make(map[string]string, len(paths)), running: make(map[string]string), established: make(map[string]string)}
	for _, path := range paths {
		// refreshInventory already parsed external files this cycle. This
		// is only a plan: conflicts checks the independently read snapshot.
		source, inspected := m.inventorySources[path]
		target := source.device
		if !inspected {
			target, _ = readDeviceFileWithLimit(path, m.maxConfigBytes)
		}
		c.wanted[path] = target
		// An unchanged exact owner keeps priority over rejected edits even
		// while its child is absent. Never infer ownership on cold start.
		if host.KMonadForms().IsBinding(target) && m.desktopOwners[path] == target {
			c.established[path] = target
		}
	}
	m.desktopOwners = c.established
	for path, state := range m.states {
		if state.process == nil {
			continue
		}
		if _, exists := c.wanted[path]; !exists {
			// Adoption and managed revisions replace the path.
			m.stopAndDelete(path, deadline)
			continue
		}
		if processStillRunning(state.process) {
			c.running[path] = state.process.inputTarget
			if c.running[path] == c.wanted[path] && host.KMonadForms().IsBinding(c.running[path]) {
				c.established[path] = c.running[path]
			}
		}
	}
	return c
}

func (c desktopClaims) conflicts(path, target string) bool {
	// A conflicting edit cannot displace the live owner. Recheck the
	// actual snapshot's target against the plan before authorizing a launch.
	if target == "" || target != c.wanted[path] {
		return true
	}
	if c.running[path] == target {
		return false
	}
	for other, active := range c.running {
		if other != path && desktopOverlap(target, active) {
			return true
		}
	}
	if c.established[path] == target {
		return false
	}
	for other, wanted := range c.wanted {
		if other == path || (wanted == "" && host.KMonadForms().IsBinding(target)) {
			continue
		}
		if desktopOverlap(target, wanted) {
			return true
		}
	}
	return false
}

func (m *manager) desktopClaimConflict(target string, allowed ...string) bool {
	inputs, err := m.configurationInputs()
	if err != nil || target == "" {
		return true
	}
	names := m.claimNames()
	isAllowed := func(path string) bool {
		for _, name := range allowed {
			if name == names.name(path) {
				return true
			}
		}
		return false
	}
	for _, path := range inputs.paths[:min(len(inputs.paths), m.maxConfigs)] {
		if isAllowed(path) {
			continue
		}
		input := inputs.read(path, nil)
		if input.err != nil && host.KMonadForms().IsBinding(target) {
			continue
		}
		if desktopOverlap(target, input.device) {
			return true
		}
	}
	for path, state := range m.states {
		if state.process != nil && !isAllowed(path) && desktopOverlap(target, state.process.inputTarget) {
			return true
		}
	}
	return false
}
