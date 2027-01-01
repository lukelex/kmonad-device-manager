package manager

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

type configurationApplyParams struct {
	ConfigurationID  string                    `json:"configuration_id,omitempty"`
	Name             string                    `json:"name,omitempty"`
	Model            ManagedConfigurationModel `json:"model"`
	ExpectedRevision *uint64                   `json:"expected_revision,omitempty"`
	rollbackTarget   uint64
	adoptExternalID  string
	operationKind    OperationKind
	operationID      string
}

type managedApplyPreparation struct {
	configuration managedConfiguration
	previous      *managedConfiguration
	previousLive  bool
	external      *externalConfiguration
	content       []byte
	snapshotPath  string
	command       string
	timeout       time.Duration
	operationID   string
}

// prepareManagedApply runs only on the reconciliation owner. It establishes
// the target revision and records progress before the bounded KMonad dry-run
// runs outside the owner.
func (m *manager) prepareManagedApply(ctx context.Context, params configurationApplyParams) commandResult {
	if ctx.Err() != nil {
		return commandDeadlineResult()
	}
	if m.managedConfigDir == "" {
		return commandResult{err: &apiError{Code: "temporary_unavailable", Message: "managed configuration storage is unavailable"}}
	}
	configuration, exists := m.managedConfigs[params.ConfigurationID]
	var previous *managedConfiguration
	previousLive := false
	if params.ConfigurationID == "" {
		id, err := newConfigurationID()
		if err != nil {
			return commandResult{err: &apiError{Code: "internal", Message: "cannot create configuration ID"}}
		}
		if params.Name == "" {
			return commandResult{err: &apiError{Code: "invalid_request", Message: "name is required when creating a configuration"}}
		}
		configuration = managedConfiguration{Version: managedConfigurationStoreVersion, Ownership: ConfigurationManaged, ID: id, Name: params.Name, Enabled: true}
	} else if !validConfigurationID(params.ConfigurationID) || !exists {
		return commandResult{err: &apiError{Code: "not_found", Message: "managed configuration does not exist"}}
	} else if params.ExpectedRevision == nil {
		return commandResult{err: &apiError{Code: "invalid_request", Message: "expected_revision is required when updating a configuration"}}
	} else if *params.ExpectedRevision != configuration.Revision {
		return commandResult{err: staleRevision(configuration.ID, *params.ExpectedRevision, configuration.Revision)}
	}
	if params.operationKind == OperationRollback {
		model, failure := m.archivedModel(configuration, params.rollbackTarget)
		if failure != nil {
			return commandResult{err: failure}
		}
		params.Model = model
	}
	if exists {
		prior := configuration
		previous = &prior
		if state := m.states[m.managedConfigurationPath(prior)]; state != nil && state.process != nil {
			previousLive = m.processHealthy(m.managedConfigurationPath(prior), state.process)
		}
	}
	if exists && !m.managedConfigurationIntact(configuration) {
		operation := m.newApplyOperation(configuration.ID)
		if params.operationID != "" {
			operation.ID = params.operationID
		}
		operation.Kind = params.operationKindOrApply()
		operation.ConfigurationRevision = configuration.Revision
		return m.finishApplyValidation(operation, validationRejected(ReasonConfigurationChanged, "the manager-owned revision was changed outside the manager", "Restore the managed revision or delete it before applying a new model.", &ResourceRef{Kind: ResourceConfiguration, ID: configuration.ID}))
	}
	var external *externalConfiguration
	if params.adoptExternalID != "" {
		candidate, known := m.externalConfigs[params.adoptExternalID]
		if !known || candidate.AdoptedBy != "" {
			return commandResult{err: &apiError{Code: "not_found", Message: "external configuration does not exist or is already adopted"}}
		}
		external = &candidate
	}
	if params.Name != "" {
		configuration.Name = params.Name
	}
	configuration.Model = params.Model
	configuration.Revision++
	configuration.ContentRevision = configuration.Revision
	content, validation := m.renderManagedConfiguration(params.Model)
	operation := m.newApplyOperation(configuration.ID)
	if params.operationID != "" {
		operation.ID = params.operationID
	}
	operation.Kind = params.operationKindOrApply()
	operation.ConfigurationRevision = configuration.Revision
	if validation.Outcome != ValidationValid {
		return m.finishApplyValidation(operation, validation)
	}
	limit := m.maxConfigBytes
	if limit <= 0 {
		limit = defaultMaxConfigBytes
	}
	if int64(len(content)) > limit {
		return m.finishApplyValidation(operation, validationRejected(ReasonConfigurationTooLarge, "candidate exceeds the configuration size limit", "Reduce the candidate size, then retry.", nil))
	}
	allowedClaims := []string{configuration.ID}
	if external != nil {
		allowedClaims = append(allowedClaims, external.Name)
	}
	if validation = m.checkCandidateInputForClaims(content, allowedClaims...); validation.Outcome != ValidationValid {
		return m.finishApplyValidation(operation, validation)
	}
	snapshot, err := createValidationSnapshot(content)
	if err != nil {
		return m.finishApplyValidation(operation, validationBlocked(ReasonDependencyUnavailable, "cannot create an apply validation snapshot", "Check the manager runtime directory, then retry.", nil))
	}
	if ctx.Err() != nil {
		_ = removeConfigSnapshot(snapshot)
		return commandDeadlineResult()
	}
	configuration.Digest = configurationDigest(content)
	if m.operations == nil {
		m.operations = make(map[string]Operation)
	}
	m.operations[operation.ID] = operation
	m.publishOperationChange(operation)
	return commandResult{result: managedApplyPreparation{
		configuration: configuration, previous: previous, previousLive: previousLive, external: external, content: content, snapshotPath: snapshot,
		command: m.kmonadCommand, timeout: m.dryRunTimeout, operationID: operation.ID,
	}}
}

func (params configurationApplyParams) operationKindOrApply() OperationKind {
	if params.operationKind != "" {
		return params.operationKind
	}
	return OperationApply
}

func (m *manager) newApplyOperation(configurationID string) Operation {
	id, err := newOperationID()
	if err != nil {
		id = "op_apply"
	}
	now := time.Now()
	return Operation{ID: id, Kind: OperationApply, State: OperationRunning,
		Resource:  ResourceRef{Kind: ResourceConfiguration, ID: configurationID},
		StartedAt: now, UpdatedAt: now, ReasonCode: ReasonOperationRunning, Reason: "validating configuration candidate"}
}

func (m *manager) finishApplyValidation(operation Operation, validation ValidationResult) commandResult {
	operation.UpdatedAt = time.Now()
	operation.Validation = &validation
	operation.State = OperationRejected
	operation.ReasonCode = validation.ReasonCode
	operation.Reason = validation.Reason
	if m.operations == nil {
		m.operations = make(map[string]Operation)
	}
	m.operations[operation.ID] = operation
	m.publishOperationChange(operation)
	m.pruneOperations()
	return commandResult{result: map[string]Operation{"operation": operation}}
}

func runManagedApplyValidation(ctx context.Context, preparation managedApplyPreparation) ValidationResult {
	err := dryRunContext(ctx, preparation.command, preparation.timeout, preparation.snapshotPath)
	if err == nil {
		return ValidationResult{Outcome: ValidationValid, ReasonCode: ReasonValidationSucceeded, Reason: "candidate passed KMonad validation"}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || isDryRunTimeout(err) {
		return validationBlocked(ReasonValidationTimedOut, "KMonad validation timed out", "Retry the apply operation after validation can complete.", nil)
	}
	if errors.Is(err, platform.ErrCommandNotFound) {
		return validationBlocked(ReasonDependencyUnavailable, "KMonad is unavailable", "Install KMonad or correct the configured command, then retry.", nil)
	}
	return validationRejected(ReasonValidationFailed, "KMonad rejected the candidate", "Correct the KMonad configuration and retry.", nil)
}

func (m *manager) finishManagedApply(ctx context.Context, preparation managedApplyPreparation, validation ValidationResult) commandResult {
	snapshotAdopted := false
	defer func() {
		if _, retained := m.prevalidated[m.managedConfigurationPath(preparation.configuration)]; !retained && !snapshotAdopted {
			_ = removeConfigSnapshot(preparation.snapshotPath)
		}
	}()
	operation, exists := m.operations[preparation.operationID]
	if !exists {
		return commandResult{err: &apiError{Code: "internal", Message: "apply operation disappeared"}}
	}
	if ctx.Err() != nil {
		validation = validationBlocked(ReasonValidationBlocked, "apply request was cancelled before persistence", "Retry the apply operation.", nil)
	}
	if validation.Outcome != ValidationValid {
		return m.finishApplyValidation(operation, validation)
	}
	// Resolve and check again at the commit point. The external dry-run is
	// intentionally outside the owner; this closes the mutable-state window
	// without re-running an unbounded command on reconciliation.
	content, current := m.renderManagedConfiguration(preparation.configuration.Model)
	if current.Outcome != ValidationValid || string(content) != string(preparation.content) {
		if current.Outcome == ValidationValid {
			current = validationBlocked(ReasonConfigurationChanged, "the keyboard input target changed during apply", "Retry the apply operation.", nil)
		}
		return m.finishApplyValidation(operation, current)
	}
	allowedClaims := []string{preparation.configuration.ID}
	if preparation.external != nil {
		allowedClaims = append(allowedClaims, preparation.external.Name)
	}
	if current = m.checkCandidateInputForClaims(content, allowedClaims...); current.Outcome != ValidationValid {
		return m.finishApplyValidation(operation, current)
	}
	if m.pendingSettings[preparation.configuration.ID] != nil {
		return m.finishApplyValidation(operation, validationBlocked(ReasonConfigurationChanged, "keyboard settings are being activated", "Retry after settings activation.", nil))
	}
	if previous := preparation.previous; previous != nil {
		current, ok := m.managedConfigs[previous.ID]
		if !ok || current.Revision != previous.Revision || !m.managedConfigurationIntact(current) {
			return m.finishApplyValidation(operation, validationBlocked(ReasonConfigurationChanged, "configuration changed during validation", "Refresh the inventory and retry.", nil))
		}
		if err := m.archiveModel(current, &preparation.configuration); err != nil {
			return m.finishApplyValidation(operation, validationBlocked(ReasonDependencyUnavailable, "cannot archive previous model", "Check manager storage.", nil))
		}
	}
	if err := m.storeManagedConfiguration(preparation.configuration, content); err != nil {
		return m.finishApplyValidation(operation, validationBlocked(ReasonDependencyUnavailable, "cannot persist the managed configuration", "Check manager state-directory access, then retry.", nil))
	}
	if preparation.external != nil {
		if err := m.markExternalConfigurationAdopted(preparation.external.ID, preparation.configuration.ID, preparation.external.Signature); err != nil {
			_ = m.removeManagedConfigurationMetadata(preparation.configuration.ID)
			return m.finishApplyValidation(operation, validationBlocked(ReasonConfigurationChanged, "external configuration changed before it could be adopted", "Refresh configurations and retry adoption.", nil))
		}
	}
	path := m.managedConfigurationPath(preparation.configuration)
	if !preparation.configuration.Enabled {
		operation.UpdatedAt = time.Now()
		operation.Validation = &validation
		operation.State = OperationSucceeded
		operation.ReasonCode = ReasonOperationSucceeded
		operation.Reason = "configuration persisted while disabled"
		m.operations[operation.ID] = operation
		m.publishOperationChange(operation)
		m.pruneOperations()
		return commandResult{result: map[string]Operation{"operation": operation}}
	}
	if m.prevalidated == nil {
		m.prevalidated = make(map[string]*validatedConfig)
	}
	device, err := deviceFileFromData(content)
	if err != nil {
		return commandResult{err: &apiError{Code: "internal", Message: "persisted configuration has no input device"}}
	}
	// A managed revision has a new immutable path. Transfer the live claim
	// only for the same target, so normal reconciliation can test compatibility
	// using the validated snapshot and restart on rejection. Rollback now owns
	// the process under the new key as well.
	if prior := preparation.previous; prior != nil && prior.Model.DeviceID == preparation.configuration.Model.DeviceID && !host.Features().SharedSupervision {
		old := m.managedConfigurationPath(*prior)
		if state := m.states[old]; state != nil && state.process != nil && state.process.control != nil && state.process.inputTarget == device && m.states[path] == nil && reflect.DeepEqual(state.process.control.preferences, m.preferencesFor(path, prior.ID)) {
			delete(m.states, old)
			m.states[path] = state
		}
	}
	m.prevalidated[path] = &validatedConfig{device: device, signature: preparation.configuration.Digest, launchPath: preparation.snapshotPath}
	m.reconcile(time.Now())
	// cmd.Start only confirms that the child was spawned. The kernel may still
	// report its pre-exec command line; poll for the owned identity rather than
	// treating one scheduling delay as a failed activation.
	confirmed := m.waitForManagedActivation(path, 500*time.Millisecond)
	operation = m.operations[operation.ID]
	operation.UpdatedAt = time.Now()
	operation.Validation = &validation
	state := m.states[path]
	if confirmed && state != nil && state.process != nil && processStillRunning(state.process) && processStartTime(state.process.pid) == state.process.info.StartTick {
		snapshotAdopted = state.process.launchPath == preparation.snapshotPath
		operation.State = OperationSucceeded
		operation.ReasonCode = ReasonOperationSucceeded
		operation.Reason = "configuration persisted and activation confirmed"
		if err := m.confirmManagedConfigurationActive(path); err != nil {
			logConfigEvent("active_revision_persist_failed", path, "could not persist the active managed revision", map[string]any{"error": err.Error()})
		}
	} else {
		m.rollbackManagedApply(preparation, &operation)
	}
	m.operations[operation.ID] = operation
	m.publishOperationChange(operation)
	m.pruneOperations()
	return commandResult{result: map[string]Operation{"operation": operation}}
}

func (m *manager) rollbackManagedApply(preparation managedApplyPreparation, operation *Operation) {
	operation.UpdatedAt = time.Now()
	operation.State = OperationFailed
	operation.ReasonCode = ReasonRuntimeActivationFailed
	operation.Reason = "configuration activation was not confirmed"
	newPath := m.managedConfigurationPath(preparation.configuration)
	if state := m.states[newPath]; state != nil {
		m.stopAndDelete(newPath, time.Now().Add(m.stopTimeout))
	}
	if validation := m.prevalidated[newPath]; validation != nil {
		_ = removeConfigSnapshot(validation.launchPath)
		delete(m.prevalidated, newPath)
	}
	if preparation.previous == nil {
		if preparation.external != nil {
			if err := m.clearExternalConfigurationAdoption(preparation.external.ID, preparation.configuration.ID); err != nil {
				operation.ReasonCode = ReasonRuntimeRollbackFailed
				operation.Reason = "activation failed and external supervision could not be restored"
				return
			}
		}
		if err := m.removeManagedConfigurationMetadata(preparation.configuration.ID); err != nil {
			operation.ReasonCode = ReasonRuntimeRollbackFailed
			operation.Reason = "activation failed and the new configuration could not be removed"
		}
		m.reconcile(time.Now())
		return
	}
	if err := m.storeManagedConfigurationMetadata(*preparation.previous); err != nil {
		operation.ReasonCode = ReasonRuntimeRollbackFailed
		operation.Reason = "activation failed and the previous revision could not be restored"
		return
	}
	m.reconcile(time.Now())
	// A restored child also needs time to exec before ownership is observable.
	previousPath := m.managedConfigurationPath(*preparation.previous)
	restarted := m.waitForManagedActivation(previousPath, 500*time.Millisecond)
	state := m.states[previousPath]
	if !preparation.previousLive || (restarted && state != nil && state.process != nil && processStillRunning(state.process) && processStartTime(state.process.pid) == state.process.info.StartTick) {
		operation.State = OperationRolledBack
		operation.ReasonCode = ReasonRuntimeRollbackSucceeded
		operation.Reason = "activation failed; the previous revision was restored"
		operation.ConfigurationRevision = preparation.previous.Revision
		return
	}
	operation.ReasonCode = ReasonRuntimeRollbackFailed
	operation.Reason = "activation failed and the previous revision could not be restarted"
}

func (m *manager) waitForManagedActivation(path string, timeout time.Duration) bool {
	if state := m.states[path]; state != nil && state.process != nil {
		timeout = max(timeout, state.process.info.ActivationTimeout)
	}
	deadline := time.Now().Add(timeout)
	var firstHealthy time.Time
	for {
		state := m.states[path]
		if state == nil || state.process == nil || !processStillRunning(state.process) || (m.runContext != nil && m.runContext.Err() != nil) {
			return false
		}
		if time.Now().After(deadline) {
			return false
		}
		if m.processHealthy(path, state.process) {
			if firstHealthy.IsZero() {
				firstHealthy = time.Now()
			}
		}
		// A successfully exec'd child can still immediately exit. Observe it
		// briefly before recording the new revision as active; a later process
		// identity check can transiently miss a still-running child.
		if !firstHealthy.IsZero() && time.Since(firstHealthy) >= 100*time.Millisecond {
			return processStillRunning(state.process) && m.processHealthy(path, state.process)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func applyManagedConfiguration(ctx context.Context, owner *manager, params configurationApplyParams) commandResult {
	prepared := owner.submitCommand(ctx, func(commandContext context.Context, m *manager) commandResult {
		return m.prepareManagedApply(commandContext, params)
	})
	if prepared.err != nil {
		return prepared
	}
	if operation, ok := prepared.result.(map[string]Operation); ok {
		return commandResult{result: operation}
	}
	preparation, ok := prepared.result.(managedApplyPreparation)
	if !ok {
		return commandResult{err: &apiError{Code: "internal", Message: "apply preparation failed"}}
	}
	validation := runManagedApplyValidation(ctx, preparation)
	finishContext := ctx
	if ctx.Err() != nil {
		finishContext = context.Background()
	}
	return owner.submitCommand(finishContext, func(commandContext context.Context, m *manager) commandResult {
		return m.finishManagedApply(commandContext, preparation, validation)
	})
}
