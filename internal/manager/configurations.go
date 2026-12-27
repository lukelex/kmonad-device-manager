package manager

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// externalConfiguration is private sidecar state. Its path and signature never
// cross the API boundary; clients receive only the corresponding Configuration.
type externalConfiguration struct {
	ID               string                 `json:"id"`
	Ownership        ConfigurationOwnership `json:"ownership"`
	Path             string                 `json:"path"`
	Name             string                 `json:"name"`
	DeviceID         string                 `json:"device_id"`
	Signature        string                 `json:"signature"`
	ContentRevision  uint64                 `json:"content_revision,omitempty"`
	AdoptedBy        string                 `json:"adopted_by,omitempty"`
	AdoptedSignature string                 `json:"adopted_signature,omitempty"`
}

type externalConfigurationRegistryFile struct {
	Configurations []externalConfiguration `json:"configurations"`
}

// Share parsed claims with discovery, never with launch validation. Keep only
// metadata so the inventory doesn't retain every configuration's source.
type externalSource struct {
	device string
	output string
	digest [sha256.Size]byte
}

func (m *manager) refreshInventory() {
	sources := resetStateMap(m.inventorySources, len(m.externalConfigs))
	m.inventorySources = sources
	ids := m.refreshDevicesWithSources(sources)
	m.refreshExternalRegistry(sources, ids)
}

func (m *manager) refreshExternalConfigurationRegistry() {
	m.refreshExternalRegistry(nil, nil)
}

func (m *manager) refreshExternalRegistry(sources map[string]externalSource, ids map[string]string) {
	if m.configDir == "" {
		return
	}
	entries, err := os.ReadDir(m.configDir)
	if err != nil {
		return
	}
	configurations := resetStateMap(m.spareExternalConfigs, len(m.externalConfigs))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".kbd") {
			continue
		}
		path := filepath.Join(m.configDir, entry.Name())
		source, ok := sources[path]
		if !ok {
			data, err := readFileLimited(path, m.configurationByteLimit())
			if err != nil {
				continue
			}
			source.device, _ = deviceFileFromData(data)
			source.digest = sha256.Sum256(data)
		}
		var device string
		if host.Features().SharedSupervision {
			device = host.KMonadForms().ScopeID(source.device)
			if host.KMonadForms().IsBinding(source.device) {
				device = opaqueDeviceID(source.device)
			}
		} else if source.device != "" {
			if identity, err := deviceID(source.device); err == nil {
				if ids == nil {
					ids = discoveredDeviceIDs()
				}
				device = ids[identity]
			}
		}
		id := opaqueExternalConfigurationID(path)
		previous := m.externalConfigs[id]
		var signature [sha256.Size * 2]byte
		hex.Encode(signature[:], source.digest[:])
		configuration := externalConfiguration{
			ID: id, Ownership: ConfigurationExternal,
			Path: path, Name: entry.Name(), Signature: previous.Signature,
			DeviceID: device, ContentRevision: revisionFromDigest(source.digest),
		}
		if previous.Signature != string(signature[:]) {
			configuration.Signature = string(signature[:])
		} else {
			if configuration.DeviceID == "" {
				configuration.DeviceID = previous.DeviceID
			}
			if previous.AdoptedBy != "" && previous.AdoptedSignature == configuration.Signature {
				configuration.AdoptedBy = previous.AdoptedBy
				configuration.AdoptedSignature = previous.AdoptedSignature
			}
		}
		configurations[configuration.ID] = configuration
	}
	m.spareExternalConfigs, m.externalConfigs = m.externalConfigs, configurations
	m.writeExternalConfigurationRegistry()
}

// A content-derived, JSON-exact positive revision survives removal, recreation,
// and manager restart without trusting a mutable filesystem timestamp.
func externalContentRevision(content []byte) uint64 {
	return revisionFromDigest(sha256.Sum256(content))
}

func revisionFromDigest(digest [sha256.Size]byte) uint64 {
	return (binary.BigEndian.Uint64(digest[:8]) >> 12) + 1
}

func (m *manager) loadExternalConfigurationRegistry() {
	if m.externalRegistryPath == "" {
		return
	}
	data, err := os.ReadFile(m.externalRegistryPath)
	if err != nil {
		return
	}
	var registry externalConfigurationRegistryFile
	if json.Unmarshal(data, &registry) != nil {
		return
	}
	if m.externalConfigs == nil {
		m.externalConfigs = make(map[string]externalConfiguration)
	}
	for _, configuration := range registry.Configurations {
		if configuration.ID != "" && configuration.Ownership == ConfigurationExternal {
			m.externalConfigs[configuration.ID] = configuration
		}
	}
}

func (m *manager) writeExternalConfigurationRegistry() error {
	if m.externalRegistryPath == "" {
		return nil
	}
	configurations := make([]externalConfiguration, 0, len(m.externalConfigs))
	for _, configuration := range m.externalConfigs {
		configurations = append(configurations, configuration)
	}
	sort.Slice(configurations, func(i, j int) bool { return configurations[i].ID < configurations[j].ID })
	data, err := json.Marshal(externalConfigurationRegistryFile{Configurations: configurations})
	if err != nil {
		return err
	}
	return writeRegistry(m.externalRegistryPath, append(data, '\n'))
}

// Avoid hashing every path for adoption checks on external-only installations.
func (m *manager) hasAdoptions() bool {
	for _, configuration := range m.externalConfigs {
		if configuration.AdoptedBy != "" && configuration.AdoptedSignature == configuration.Signature {
			return true
		}
	}
	return false
}

func (m *manager) externalConfigurationIsAdopted(path string) bool {
	configuration, exists := m.externalConfigs[opaqueExternalConfigurationID(path)]
	return exists && configuration.AdoptedBy != "" && configuration.AdoptedSignature == configuration.Signature
}

func (m *manager) markExternalConfigurationAdopted(externalID, managedID, signature string) error {
	configuration, exists := m.externalConfigs[externalID]
	if !exists || configuration.Signature != signature {
		return os.ErrNotExist
	}
	data, err := readFileLimited(configuration.Path, m.configurationByteLimit())
	if err != nil || configurationDigest(data) != signature {
		return os.ErrNotExist
	}
	configuration.AdoptedBy = managedID
	configuration.AdoptedSignature = signature
	m.externalConfigs[externalID] = configuration
	if err := m.writeExternalConfigurationRegistry(); err != nil {
		configuration.AdoptedBy = ""
		configuration.AdoptedSignature = ""
		m.externalConfigs[externalID] = configuration
		return err
	}
	return nil
}

func (m *manager) clearExternalConfigurationAdoption(externalID, managedID string) error {
	configuration, exists := m.externalConfigs[externalID]
	if !exists || configuration.AdoptedBy != managedID {
		return nil
	}
	previous := configuration
	configuration.AdoptedBy = ""
	configuration.AdoptedSignature = ""
	m.externalConfigs[externalID] = configuration
	if err := m.writeExternalConfigurationRegistry(); err != nil {
		m.externalConfigs[externalID] = previous
		return err
	}
	return nil
}

func (m *manager) clearExternalConfigurationAdoptionsForManaged(managedID string) error {
	previous := make(map[string]externalConfiguration)
	for id, configuration := range m.externalConfigs {
		if configuration.AdoptedBy != managedID {
			continue
		}
		previous[id] = configuration
		configuration.AdoptedBy = ""
		configuration.AdoptedSignature = ""
		m.externalConfigs[id] = configuration
	}
	if len(previous) == 0 {
		return nil
	}
	if err := m.writeExternalConfigurationRegistry(); err != nil {
		for id, configuration := range previous {
			m.externalConfigs[id] = configuration
		}
		return err
	}
	return nil
}

func (m *manager) managedConfigurationIntact(configuration managedConfiguration) bool {
	_, intact := m.readManagedRevision(configuration, m.managedConfigurationPath(configuration))
	return intact
}

func (m *manager) readManagedRevision(configuration managedConfiguration, path string) ([]byte, bool) {
	data, err := readFileLimited(path, m.configurationByteLimit())
	intact := err == nil && matchesDigest(data, configuration.Digest)
	if m.managedTampered == nil {
		m.managedTampered = make(map[string]bool)
	}
	m.managedTampered[configuration.ID] = !intact
	if !intact {
		return nil, false
	}
	return data, true
}

func (m *manager) configurationByteLimit() int64 {
	if m.maxConfigBytes > 0 {
		return m.maxConfigBytes
	}
	return defaultMaxConfigBytes
}

func opaqueExternalConfigurationID(path string) string {
	digest := sha256.Sum256([]byte(path))
	return "cfg_" + hex.EncodeToString(digest[:16])
}

func discoveredDeviceIDs() map[string]string {
	discovered, err := discoverKeyboardDevices()
	if err != nil {
		return nil
	}
	ids := make(map[string]string, len(discovered))
	for _, candidate := range discovered {
		if identity, err := deviceID(candidate.nodePath); err == nil {
			if _, exists := ids[identity]; !exists {
				ids[identity] = candidate.device.ID
			}
		}
	}
	return ids
}

func (m *manager) configurationList() []Configuration {
	m.refreshInventory()
	configurations := make([]Configuration, 0, len(m.managedConfigs)+len(m.externalConfigs))
	latest := m.latestConfigurationOperations()
	for _, managed := range m.managedConfigs {
		configurations = append(configurations, m.managedConfigurationResource(managed, latest[managed.ID]))
	}
	for _, external := range m.externalConfigs {
		configurations = append(configurations, m.externalConfigurationResource(external))
	}
	sort.Slice(configurations, func(i, j int) bool { return configurations[i].ID < configurations[j].ID })
	return configurations
}

func (m *manager) managedConfigurationResource(configuration managedConfiguration, last *Operation) Configuration {
	path := m.managedConfigurationPath(configuration)
	runtime := m.runtimeForConfiguration(path, configuration.Model.DeviceID, configuration.Enabled)
	if _, intact := m.readManagedRevision(configuration, path); !intact {
		runtime = RuntimeState{Phase: RuntimeFailed, ReasonCode: ReasonConfigurationChanged, Reason: "manager-owned revision was changed outside the manager"}
	}
	activeRevision := configuration.ActiveRevision
	if runtime.Phase == RuntimeRunning {
		activeRevision = configuration.ContentRevision
	}
	return Configuration{ID: configuration.ID, Name: configuration.Name, Ownership: ConfigurationManaged,
		Enabled: configuration.Enabled, DeviceID: configuration.Model.DeviceID, DesiredRevision: configuration.Revision,
		ActiveRevision: activeRevision, Runtime: runtime, LastOperation: last}
}

func (m *manager) externalConfigurationResource(configuration externalConfiguration) Configuration {
	if configuration.AdoptedBy != "" && configuration.AdoptedSignature == configuration.Signature {
		return Configuration{ID: configuration.ID, Name: configuration.Name, Ownership: ConfigurationExternal,
			Enabled: false, DeviceID: configuration.DeviceID, ContentRevision: configuration.ContentRevision,
			Runtime: RuntimeState{Phase: RuntimeStopped, ReasonCode: ReasonConfigurationAdoptionRequired, Reason: "external configuration is represented by a managed configuration"}}
	}
	runtime := m.runtimeForConfiguration(configuration.Path, configuration.DeviceID, true)
	return Configuration{ID: configuration.ID, Name: configuration.Name, Ownership: ConfigurationExternal,
		Enabled: true, DeviceID: configuration.DeviceID, ContentRevision: configuration.ContentRevision, Runtime: runtime}
}

func (m *manager) runtimeForConfiguration(path, deviceID string, enabled bool) RuntimeState {
	if _, conflict := m.duplicates[path]; conflict && enabled && host.Features().SharedSupervision {
		return RuntimeState{Phase: RuntimeDuplicate, ReasonCode: ReasonRuntimeDuplicateDevice, Reason: "keyboard capture conflicts with another configuration"}
	}
	if !enabled {
		return RuntimeState{Phase: RuntimeDisabled, ReasonCode: ReasonConfigurationDisabled, Reason: "configuration is disabled"}
	}
	if state := m.states[path]; state != nil {
		if state.process != nil && m.reportedHealthy(path, state.process) {
			return RuntimeState{Phase: RuntimeRunning, ReasonCode: ReasonRuntimeRunning, Reason: "process healthy", Connected: true, Healthy: true, FailureCount: state.failures}
		}
		phase := runtimePhase(state.phase)
		if phase == RuntimeRunning {
			return RuntimeState{Phase: RuntimeWaiting, ReasonCode: ReasonRuntimeStarting, Reason: "waiting for a healthy mapping process", FailureCount: state.failures}
		}
		code, reason := ReasonRuntimeWaitingForDevice, "configuration is waiting for its keyboard"
		if phase == RuntimeFailed {
			code, reason = ReasonRuntimeActivationFailed, "configuration is waiting to retry after a failed activation"
		} else if phase == RuntimeDuplicate {
			code, reason = ReasonRuntimeDuplicateDevice, "another configuration currently claims this keyboard"
		} else if phase == RuntimeStopped {
			code, reason = ReasonRuntimeStopped, "configuration process is stopped"
		}
		var retryAt *time.Time
		if !state.retryAfter.IsZero() {
			retry := state.retryAfter
			retryAt = &retry
		}
		return RuntimeState{Phase: phase, ReasonCode: code, Reason: reason, RetryAt: retryAt, FailureCount: state.failures}
	}
	if device, exists := m.devices[deviceID]; exists {
		return RuntimeState{Phase: RuntimeWaiting, ReasonCode: device.ReasonCode, Reason: device.Reason, Connected: device.Availability == DeviceConnected}
	}
	return RuntimeState{Phase: RuntimeDiscovered, ReasonCode: ReasonConfigurationDiscovered, Reason: "configuration is awaiting reconciliation"}
}

func (m *manager) latestConfigurationOperations() map[string]*Operation {
	if len(m.managedConfigs) == 0 || len(m.operations) == 0 {
		return nil
	}
	result := make(map[string]*Operation, min(len(m.managedConfigs), len(m.operations)))
	for _, operation := range m.operations {
		id := operation.Resource.ID
		if _, managed := m.managedConfigs[id]; !managed || operation.Resource.Kind != ResourceConfiguration {
			continue
		}
		latest := result[id]
		if latest == nil {
			candidate := operation
			result[id] = &candidate
		} else if operation.UpdatedAt.After(latest.UpdatedAt) || (operation.UpdatedAt.Equal(latest.UpdatedAt) && operation.ID > latest.ID) {
			*latest = operation
		}
	}
	return result
}

func runtimePhase(phase configPhase) RuntimePhase {
	switch phase {
	case phaseValidating:
		return RuntimeValidating
	case phaseWaiting:
		return RuntimeWaiting
	case phaseRunning:
		return RuntimeRunning
	case phaseFailed:
		return RuntimeFailed
	case phaseDuplicate:
		return RuntimeDuplicate
	case phaseStopped:
		return RuntimeStopped
	default:
		return RuntimeDiscovered
	}
}
