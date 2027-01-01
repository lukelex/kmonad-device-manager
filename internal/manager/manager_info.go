package manager

import "github.com/lukelex/kmonad-device-manager/internal/platform"

func (m *manager) managerInfo() ManagerInfo {
	capabilities := managerCapabilities()
	if (m.kmonad.Features != nil && !m.kmonad.Features.Control) || (host.Features().SharedSupervision && m.kmonad.Features == nil) {
		for i, c := range capabilities {
			if c.Name == CapabilityRuntimeControl {
				capabilities[i] = Capability{Name: c.Name, ReasonCode: ReasonOperationUnsupported, Reason: "selected engine does not advertise a control pipe"}
			}
		}
	}
	return ManagerInfo{
		APIVersions:     []int{1},
		Platform:        host.Platform(),
		PlatformVersion: host.PlatformVersion(),
		Backend:         host.Backend(),
		BackendVersion:  host.BackendVersion(),
		KMonad:          normalizedKMonadInfo(m.kmonad),
		StateRevision:   m.stateRevision,
		EventCursor: EventCursor{
			EventID:       m.nextEventID,
			StateRevision: m.stateRevision,
		},
		Limits: ManagerLimits{
			MaxConfigurations:     m.maxConfigs,
			MaxConfigurationBytes: m.maxConfigBytes,
			CommandQueue:          managerCommandQueueSize,
			EventHistory:          maxRetainedEvents,
			EventSubscriberQueue:  eventSubscriberBuffer,
			APIMaxClients:         apiMaxClients,
			APIInFlightRequests:   apiMaxInFlight,
			APIFrameBytes:         apiFrameLimit,
			DefaultDeadlineMS:     apiDefaultDeadline.Milliseconds(),
		},
		Capabilities: capabilities,
		Limitations:  managerLimitations(),
		Health:       m.managerHealth(),
	}
}

func managerCapabilities() []Capability {
	return managerCapabilitiesFor(canSupervise(), host.Features())
}

func managerCapabilitiesFor(supported bool, f platform.Features) []Capability {
	capability := func(name CapabilityName, enabled bool) Capability {
		if !supported || !enabled {
			return Capability{Name: name, ReasonCode: ReasonPlatformUnsupported, Reason: "not available on this platform backend"}
		}
		return Capability{Name: name, Available: true, ReasonCode: ReasonCapabilityAvailable, Reason: "available on the " + f.Description + " backend"}
	}
	return []Capability{
		capability(CapabilityDeviceDiscovery, f.Discovery),
		capability(CapabilityDeviceIdentification, f.Discovery && f.Identification),
		capability(CapabilityCandidateValidation, f.Validation),
		capability(CapabilityManagedConfigurations, f.Rendering && f.Validation),
		capability(CapabilityExternalConfigurationAdoption, f.Adoption && f.Rendering && f.Validation),
		capability(CapabilityEventStream, true),
		capability(CapabilityMultipleIndependentKeyboards, f.PerDevice && f.IndependentKeyboards),
		capability(CapabilityAutomaticHotplugRecovery, f.Hotplug),
		capability(CapabilityPerDeviceMapping, f.PerDevice),
		capability(CapabilityInputTargetDeviceFile, f.DeviceFile),
		capability(CapabilityConfigurationContentRead, true),
		capability(CapabilityRuntimeControl, f.DeviceFile || f.SharedSupervision),
		capability(CapabilityConfigurationExport, f.Rendering),
		capability(CapabilityDeviceInputScan, f.Discovery && f.InputScan),
	}
}

func managerLimitations() []FeatureLimitation {
	if host.KMonadForms().SerialInput != "" {
		return []FeatureLimitation{
			{ID: "input.experimental_serial", ReasonCode: ReasonCandidateUnsupported, Summary: "Experimental exact capture requires a verified unique serial and a compatible KMonad fork.", Remediation: "Use distinct serial bindings or one explicit shared scope."},
			{ID: "api.local_same_user_only", ReasonCode: ReasonOperationUnsupported, Summary: "The local API is restricted to the manager user.", Remediation: "Run clients as the same user."},
		}
	}
	if host.Features().SharedSupervision {
		return []FeatureLimitation{
			{ID: "input.shared_capture", ReasonCode: ReasonCandidateUnsupported, Summary: "Only one explicit shared input can run at a time.", Remediation: "Use a native " + host.KMonadForms().SharedInput + " input in one external .kbd file."},
			{ID: "input.shared_scope_required", ReasonCode: ReasonCandidateUnsupported, Summary: "Shared capture cannot bind a managed configuration to a physical device.", Remediation: "Use scope:all for an explicit session-wide mapping."},
			{ID: "api.local_same_user_only", ReasonCode: ReasonOperationUnsupported, Summary: "The local API is restricted to the manager user.", Remediation: "Run clients as the same user."},
		}
	}
	return []FeatureLimitation{
		{ID: "platform.linux_evdev_only", ReasonCode: ReasonPlatformUnsupported, Summary: "Per-device mappings currently require the Linux evdev backend.", Remediation: "Use the manager on Linux with evdev input devices."},
		{ID: "input.device_file_only", ReasonCode: ReasonCandidateUnsupported, Summary: "Only KMonad device-file input targets are supported.", Remediation: "Use a device-file input or a manager-owned configuration model."},
		{ID: "configuration.external_read_only", ReasonCode: ReasonConfigurationExternalReadOnly, Summary: "External configurations remain read-only until explicitly adopted.", Remediation: "Adopt a representable external configuration before editing it through the manager."},
		{ID: "api.local_same_user_only", ReasonCode: ReasonOperationUnsupported, Summary: "The manager API is available only through the same-user local Unix socket.", Remediation: "Run a client as the manager user on the same host."},
	}
}
