package manager

import "time"

// The types in this file are the versioned manager-domain vocabulary used by
// the local API. They intentionally contain no platform locators, file paths,
// or process identifiers.

type ResourceKind string

const (
	ResourceManager       ResourceKind = "manager"
	ResourceDevice        ResourceKind = "device"
	ResourceConfiguration ResourceKind = "configuration"
	ResourceOperation     ResourceKind = "operation"
	ResourceDiagnostic    ResourceKind = "diagnostic"
)

type ResourceRef struct {
	Kind ResourceKind `json:"kind"`
	ID   string       `json:"id"`
}

type DeviceAvailability string

const (
	DeviceConnected    DeviceAvailability = "connected"
	DeviceDisconnected DeviceAvailability = "disconnected"
	DeviceInaccessible DeviceAvailability = "inaccessible"
	DeviceUnsupported  DeviceAvailability = "unsupported"
	DeviceConflicting  DeviceAvailability = "conflicting"
)

// DeviceRole identifies whether a keyboard-capable device is usable as a
// configuration input. Clients must treat all explicit non-input roles as
// non-configurable.
type DeviceRole string

const (
	DeviceRoleInput         DeviceRole = "input"
	DeviceRoleManagerOutput DeviceRole = "manager_output"
)

type IdentityStability string

const (
	IdentitySerial   IdentityStability = "serial"
	IdentityTopology IdentityStability = "topology"
	IdentityPlatform IdentityStability = "platform"
	IdentityUnknown  IdentityStability = "unknown"
)

type Device struct {
	ID                string             `json:"id"`
	DisplayName       string             `json:"display_name"`
	Role              DeviceRole         `json:"role"`
	Vendor            string             `json:"vendor,omitempty"`
	Product           string             `json:"product,omitempty"`
	Serial            string             `json:"serial,omitempty"`
	Availability      DeviceAvailability `json:"availability"`
	IdentityStability IdentityStability  `json:"identity_stability"`
	ConfiguredBy      []string           `json:"configured_by"`
	RuntimeConflict   bool               `json:"runtime_conflict"`
	ReasonCode        ReasonCode         `json:"reason_code"`
	Reason            string             `json:"reason"`
}

// InputScan is a read-only, versioned attestation of the key events one
// connected device can emit. It records facts only: it never infers a layout,
// product, or geometry, and it never changes a mapping. UnmappedCount is the
// number of distinct reported codes without a token in TokenNamespace.
type InputScan struct {
	DeviceID       string    `json:"device_id"`
	TokenNamespace string    `json:"token_namespace"`
	Keys           []string  `json:"keys"`
	UnmappedCount  int       `json:"unmapped_count"`
	Generation     int       `json:"generation"`
	Digest         string    `json:"digest"`
	ObservedAt     time.Time `json:"observed_at"`
}

type ConfigurationOwnership string

const (
	ConfigurationManaged  ConfigurationOwnership = "managed"
	ConfigurationExternal ConfigurationOwnership = "external"
)

type RuntimePhase string

const (
	RuntimeDiscovered RuntimePhase = "discovered"
	RuntimeValidating RuntimePhase = "validating"
	RuntimeWaiting    RuntimePhase = "waiting"
	RuntimeApplying   RuntimePhase = "applying"
	RuntimeRunning    RuntimePhase = "running"
	RuntimeBackoff    RuntimePhase = "backoff"
	RuntimeFailed     RuntimePhase = "failed"
	RuntimeDuplicate  RuntimePhase = "duplicate"
	RuntimeStopped    RuntimePhase = "stopped"
	RuntimeDisabled   RuntimePhase = "disabled"
	RuntimeRecovering RuntimePhase = "recovering"
)

type RuntimeState struct {
	Phase        RuntimePhase `json:"phase"`
	ReasonCode   ReasonCode   `json:"reason_code"`
	Reason       string       `json:"reason"`
	Connected    bool         `json:"connected"`
	Healthy      bool         `json:"healthy"`
	RetryAt      *time.Time   `json:"retry_at,omitempty"`
	FailureCount int          `json:"failure_count"`
}

type Configuration struct {
	ID              string                 `json:"id"`
	Name            string                 `json:"name"`
	Ownership       ConfigurationOwnership `json:"ownership"`
	Enabled         bool                   `json:"enabled"`
	DeviceID        string                 `json:"device_id"`
	DesiredRevision uint64                 `json:"desired_revision"`
	ActiveRevision  uint64                 `json:"active_revision"`
	ContentRevision uint64                 `json:"content_revision,omitempty"`
	Runtime         RuntimeState           `json:"runtime"`
	LastOperation   *Operation             `json:"last_operation,omitempty"`
}

// ManagerHealth summarizes the service's public operational health without
// disclosing host process IDs, filesystem locations, or platform handles.
type ManagerHealth struct {
	Healthy             bool       `json:"healthy"`
	ReasonCode          ReasonCode `json:"reason_code"`
	Reason              string     `json:"reason"`
	LastProgressAt      *time.Time `json:"last_progress_at,omitempty"`
	ReconcileCount      uint64     `json:"reconcile_count"`
	FailureCount        uint64     `json:"failure_count"`
	MetricsAvailable    bool       `json:"metrics_available"`
	StatusWriteFailures uint64     `json:"status_write_failures"`
}

// Snapshot is the point-in-time public state owned by the reconciliation
// goroutine. StateRevision advances only when a public state transition is
// published as an event; unchanged reads and reconciliation keep it stable.
type Snapshot struct {
	Runtime        map[string]*runtimeStatus `json:"runtime,omitempty"`
	Typing         map[string]*TypingSummary `json:"typing,omitempty"`
	StateRevision  uint64                    `json:"state_revision"`
	EventCursor    EventCursor               `json:"event_cursor"`
	Devices        []Device                  `json:"devices"`
	Configurations []Configuration           `json:"configurations"`
	Operations     []Operation               `json:"operations"`
	Diagnostics    []Diagnostic              `json:"diagnostics"`
	Health         ManagerHealth             `json:"health"`
}

// EventCursor is the resumable point emitted by a snapshot. ServerID changes
// when the manager restarts; EventID is meaningful only for that server.
type EventCursor struct {
	Cursor        string `json:"cursor,omitempty"`
	ServerID      string `json:"server_id"`
	EventID       uint64 `json:"event_id"`
	StateRevision uint64 `json:"state_revision"`
}

// ManagerInfo is public manager metadata that a client can read without
// discovering devices or changing the supervised configuration lifecycle.
type ManagerInfo struct {
	APIVersions     []int               `json:"api_versions"`
	ManagerVersion  string              `json:"manager_version"`
	ServerID        string              `json:"server_id"`
	Platform        string              `json:"platform"`
	PlatformVersion string              `json:"platform_version,omitempty"`
	Backend         string              `json:"backend"`
	BackendVersion  string              `json:"backend_version,omitempty"`
	KMonad          KMonadInfo          `json:"kmonad"`
	StateRevision   uint64              `json:"state_revision"`
	EventCursor     EventCursor         `json:"event_cursor"`
	Limits          ManagerLimits       `json:"limits"`
	Capabilities    []Capability        `json:"capabilities"`
	Limitations     []FeatureLimitation `json:"limitations"`
	Health          ManagerHealth       `json:"health"`
}

// FeatureLimitation describes a stable boundary of the current manager
// implementation without exposing platform locators or internal details.
type FeatureLimitation struct {
	ID          string     `json:"id"`
	ReasonCode  ReasonCode `json:"reason_code"`
	Summary     string     `json:"summary"`
	Remediation string     `json:"remediation"`
}

type KMonadCompatibility string

const (
	KMonadCompatibilityCompatible   KMonadCompatibility = "compatible"
	KMonadCompatibilityIncompatible KMonadCompatibility = "incompatible"
	KMonadCompatibilityUnknown      KMonadCompatibility = "unknown"
	KMonadCompatibilityUnavailable  KMonadCompatibility = "unavailable"
)

// KMonadInfo is the manager's bounded version probe and current executable
// availability. It intentionally excludes the executable path and raw output.
type EngineCapabilities struct {
	Control    bool `json:"control"`
	StateFile  bool `json:"state_file"`
	StatusJSON bool `json:"status_json"`
}

type KMonadInfo struct {
	Features      *EngineCapabilities `json:"features,omitempty"`
	Source        string              `json:"source,omitempty"`
	Available     bool                `json:"available"`
	Version       string              `json:"version,omitempty"`
	Compatibility KMonadCompatibility `json:"compatibility"`
	ReasonCode    ReasonCode          `json:"reason_code"`
	Reason        string              `json:"reason"`
}

// ManagerLimits are public request and retained-state bounds. They omit
// filesystem, network, cgroup, and process implementation details.
type ManagerLimits struct {
	MaxConfigurations     int   `json:"max_configurations"`
	MaxConfigurationBytes int64 `json:"max_configuration_bytes"`
	CommandQueue          int   `json:"command_queue"`
	EventHistory          int   `json:"event_history"`
	EventSubscriberQueue  int   `json:"event_subscriber_queue"`
	APIMaxClients         int   `json:"api_max_clients"`
	APIInFlightRequests   int   `json:"api_in_flight_requests"`
	APIFrameBytes         int   `json:"api_frame_bytes"`
	DefaultDeadlineMS     int64 `json:"default_deadline_ms"`
}

// ManagedConfigurationModel is a platform-neutral candidate for a future
// manager-owned configuration. Behavior must not contain a KMonad defcfg,
// input target, or output target: the manager resolves DeviceID and renders
// the complete platform-owned configuration header itself.
type ManagedConfigurationModel struct {
	DeviceID string `json:"device_id"`
	Behavior string `json:"behavior"`
}

type ValidationOutcome string

const (
	ValidationValid    ValidationOutcome = "valid"
	ValidationRejected ValidationOutcome = "rejected"
	ValidationBlocked  ValidationOutcome = "blocked"
)

type ValidationResult struct {
	Outcome         ValidationOutcome `json:"outcome"`
	ReasonCode      ReasonCode        `json:"reason_code"`
	Reason          string            `json:"reason"`
	CandidateDigest string            `json:"candidate_digest,omitempty"`
	Diagnostics     []Diagnostic      `json:"diagnostics"`
}

type DiagnosticSeverity string

const (
	DiagnosticOK        DiagnosticSeverity = "ok"
	DiagnosticWarning   DiagnosticSeverity = "warning"
	DiagnosticTemporary DiagnosticSeverity = "temporary"
	DiagnosticError     DiagnosticSeverity = "error"
)

type Diagnostic struct {
	ID          string              `json:"id"`
	Severity    DiagnosticSeverity  `json:"severity"`
	ReasonCode  ReasonCode          `json:"reason_code"`
	Summary     string              `json:"summary"`
	Remediation string              `json:"remediation"`
	Resource    *ResourceRef        `json:"resource,omitempty"`
	Location    *DiagnosticLocation `json:"location,omitempty"`
}

// DiagnosticLocation identifies a half-open, 1-based range in client-supplied
// text. Clients must treat an absent location, or an unknown scope, as unmapped.
type DiagnosticLocation struct {
	Scope       string `json:"scope"`
	StartLine   int    `json:"start_line"`
	StartColumn int    `json:"start_column"`
	EndLine     int    `json:"end_line"`
	EndColumn   int    `json:"end_column"`
}

type CapabilityName string

const (
	CapabilityDeviceDiscovery               CapabilityName = "device_discovery"
	CapabilityDeviceIdentification          CapabilityName = "device_identification"
	CapabilityCandidateValidation           CapabilityName = "candidate_validation"
	CapabilityManagedConfigurations         CapabilityName = "managed_configurations"
	CapabilityExternalConfigurationAdoption CapabilityName = "external_configuration_adoption"
	CapabilityEventStream                   CapabilityName = "event_stream"
	CapabilityMultipleIndependentKeyboards  CapabilityName = "multiple_independent_keyboards"
	CapabilityAutomaticHotplugRecovery      CapabilityName = "automatic_hotplug_recovery"
	CapabilityPerDeviceMapping              CapabilityName = "per_device_mapping"
	CapabilityInputTargetDeviceFile         CapabilityName = "input_target_device_file"
	CapabilityRuntimeControl                CapabilityName = "runtime_control"
	CapabilityConfigurationContentRead      CapabilityName = "configuration_content_read"
	CapabilityConfigurationExport           CapabilityName = "configuration_export"
	CapabilityDeviceInputScan               CapabilityName = "device_input_scan"
)

type Capability struct {
	Name       CapabilityName `json:"name"`
	Available  bool           `json:"available"`
	ReasonCode ReasonCode     `json:"reason_code"`
	Reason     string         `json:"reason"`
}

type OperationKind string

const (
	OperationIdentify  OperationKind = "identify"
	OperationProbe     OperationKind = "probe"
	OperationValidate  OperationKind = "validate"
	OperationApply     OperationKind = "apply"
	OperationRollback  OperationKind = "rollback"
	OperationAdopt     OperationKind = "adopt"
	OperationLifecycle OperationKind = "lifecycle"
)

type OperationState string

const (
	OperationQueued     OperationState = "queued"
	OperationRunning    OperationState = "running"
	OperationWaiting    OperationState = "waiting"
	OperationCancelling OperationState = "cancelling"
	OperationSucceeded  OperationState = "succeeded"
	OperationRejected   OperationState = "rejected"
	OperationFailed     OperationState = "failed"
	OperationRolledBack OperationState = "rolled_back"
	OperationCancelled  OperationState = "cancelled"
)

type Operation struct {
	ID                    string            `json:"id"`
	Kind                  OperationKind     `json:"kind"`
	State                 OperationState    `json:"state"`
	Resource              ResourceRef       `json:"resource"`
	StartedAt             time.Time         `json:"started_at"`
	UpdatedAt             time.Time         `json:"updated_at"`
	ReasonCode            ReasonCode        `json:"reason_code"`
	Reason                string            `json:"reason"`
	Validation            *ValidationResult `json:"validation,omitempty"`
	ConfigurationRevision uint64            `json:"configuration_revision,omitempty"`
}

type EventType string

const (
	EventDeviceAdded                 EventType = "device.added"
	EventDeviceAvailabilityChanged   EventType = "device.availability_changed"
	EventConfigurationChanged        EventType = "configuration.changed"
	EventConfigurationRuntimeChanged EventType = "configuration.runtime_changed"
	EventConfigurationRejected       EventType = "configuration.rejected"
	EventConfigurationRolledBack     EventType = "configuration.rolled_back"
	EventOperationChanged            EventType = "operation.changed"
	EventDiagnosticChanged           EventType = "diagnostic.changed"
	EventManagerResyncRequired       EventType = "manager.resync_required"
)

type Event struct {
	Cursor        string         `json:"cursor,omitempty"`
	EventID       uint64         `json:"event_id"`
	StateRevision uint64         `json:"state_revision"`
	Time          time.Time      `json:"time"`
	Type          EventType      `json:"event_type"`
	Resource      ResourceRef    `json:"resource"`
	ReasonCode    ReasonCode     `json:"reason_code"`
	Data          map[string]any `json:"data"`
}

// ReasonCode is a stable, machine-readable explanation for a resource state,
// operation outcome, or diagnostic. Its display text is deliberately separate.
type ReasonCode string

const (
	ReasonDeviceConnected         ReasonCode = "device_connected"
	ReasonDeviceDisconnected      ReasonCode = "device_disconnected"
	ReasonDeviceInaccessible      ReasonCode = "device_inaccessible"
	ReasonDeviceUnsupported       ReasonCode = "device_unsupported"
	ReasonDeviceConflicting       ReasonCode = "device_conflicting"
	ReasonDeviceIdentityAmbiguous ReasonCode = "device_identity_ambiguous"
	ReasonDeviceManagerOutput     ReasonCode = "device_manager_output"

	ReasonConfigurationDiscovered       ReasonCode = "configuration_discovered"
	ReasonConfigurationDisabled         ReasonCode = "configuration_disabled"
	ReasonConfigurationExternalReadOnly ReasonCode = "configuration_external_read_only"
	ReasonConfigurationAdoptionRequired ReasonCode = "configuration_adoption_required"
	ReasonConfigurationRevisionStale    ReasonCode = "configuration_revision_stale"
	ReasonConfigurationLimitReached     ReasonCode = "configuration_limit_reached"
	ReasonConfigurationChanged          ReasonCode = "configuration_changed"
	ReasonConfigurationTooLarge         ReasonCode = "configuration_too_large"

	ReasonValidationSucceeded  ReasonCode = "validation_succeeded"
	ReasonValidationFailed     ReasonCode = "validation_failed"
	ReasonValidationTimedOut   ReasonCode = "validation_timed_out"
	ReasonValidationBlocked    ReasonCode = "validation_blocked"
	ReasonCandidateUnsupported ReasonCode = "candidate_unsupported"

	ReasonRuntimeStarting              ReasonCode = "runtime_starting"
	ReasonRuntimeRunning               ReasonCode = "runtime_running"
	ReasonRuntimeWaitingForDevice      ReasonCode = "runtime_waiting_for_device"
	ReasonRuntimeBackoff               ReasonCode = "runtime_backoff"
	ReasonRuntimeProcessExited         ReasonCode = "runtime_process_exited"
	ReasonRuntimeWatchdogTimeout       ReasonCode = "runtime_watchdog_timeout"
	ReasonRuntimeProcessUnhealthy      ReasonCode = "runtime_process_unhealthy"
	ReasonRuntimeOwnershipLost         ReasonCode = "runtime_ownership_lost"
	ReasonRuntimeDuplicateDevice       ReasonCode = "runtime_duplicate_device"
	ReasonRuntimePendingUpdateRejected ReasonCode = "runtime_pending_update_rejected"
	ReasonRuntimeActivationFailed      ReasonCode = "runtime_activation_failed"
	ReasonRuntimeRollbackSucceeded     ReasonCode = "runtime_rollback_succeeded"
	ReasonRuntimeRollbackFailed        ReasonCode = "runtime_rollback_failed"
	ReasonRuntimeStopped               ReasonCode = "runtime_stopped"

	ReasonOperationQueued          ReasonCode = "operation_queued"
	ReasonOperationRunning         ReasonCode = "operation_running"
	ReasonOperationSucceeded       ReasonCode = "operation_succeeded"
	ReasonOperationCancelled       ReasonCode = "operation_cancelled"
	ReasonOperationTimedOut        ReasonCode = "operation_timed_out"
	ReasonOperationUnsupported     ReasonCode = "operation_unsupported"
	ReasonCapabilityAvailable      ReasonCode = "capability_available"
	ReasonManagerHealthy           ReasonCode = "manager_healthy"
	ReasonManagerStarting          ReasonCode = "manager_starting"
	ReasonManagerResyncRequired    ReasonCode = "manager_resync_required"
	ReasonDiagnosticResolved       ReasonCode = "diagnostic_resolved"
	ReasonKMonadCompatible         ReasonCode = "kmonad_compatible"
	ReasonKMonadVersionUnknown     ReasonCode = "kmonad_version_unknown"
	ReasonKMonadVersionUnsupported ReasonCode = "kmonad_version_unsupported"
	ReasonPlatformUnsupported      ReasonCode = "platform_unsupported"

	ReasonDependencyUnavailable ReasonCode = "dependency_unavailable"
	ReasonPermissionDenied      ReasonCode = "permission_denied"
	ReasonInternal              ReasonCode = "internal"
)
