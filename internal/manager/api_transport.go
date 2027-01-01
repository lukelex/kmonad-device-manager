package manager

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

const (
	apiFrameLimit      = 1 << 20
	apiMaxInFlight     = 32
	apiMaxClients      = 64
	apiDefaultDeadline = 30 * time.Second
)

type apiServer struct {
	listener       platform.APIListener
	serverID       string
	managerVersion string
	owner          *manager

	mu        sync.Mutex
	closed    bool
	nextID    uint64
	clients   map[uint64]platform.APIConnection
	finished  chan struct{}
	closeOnce sync.Once
}

type deviceListResult struct {
	Devices []Device `json:"devices"`
}

type configurationListResult struct {
	Configurations []Configuration `json:"configurations"`
}

type eventSubscriptionResult struct {
	SubscriptionID uint64 `json:"subscription_id"`
	ServerID       string `json:"server_id"`
	StateRevision  uint64 `json:"state_revision"`
	LatestEventID  uint64 `json:"latest_event_id"`
}

type apiRequest struct {
	Type           string          `json:"type"`
	ID             string          `json:"id"`
	Method         string          `json:"method"`
	Params         json.RawMessage `json:"params"`
	DeadlineMS     *int            `json:"deadline_ms,omitempty"`
	IdempotencyKey string          `json:"idempotency_key,omitempty"`
}

type revisionConflict struct {
	Expected uint64 `json:"expected_revision"`
	Current  uint64 `json:"current_revision"`
}

func staleRevision(id string, expected, current uint64) *apiError {
	return &apiError{Code: "stale_revision", Message: "configuration changed; refresh the inventory", Resource: &ResourceRef{Kind: ResourceConfiguration, ID: id}, Details: &revisionConflict{expected, current}, Remediation: "Inspect the latest revision before submitting a new request with a fresh key."}
}

type apiError struct {
	Retryable   bool              `json:"retryable"`
	Remediation string            `json:"remediation,omitempty"`
	Resource    *ResourceRef      `json:"resource,omitempty"`
	Details     *revisionConflict `json:"details,omitempty"`
	Code        string            `json:"code"`
	Message     string            `json:"message"`
}

type apiResponse struct {
	Type   string    `json:"type"`
	ID     string    `json:"id"`
	Result any       `json:"result,omitempty"`
	Error  *apiError `json:"error,omitempty"`
}

type apiResponseWriter struct {
	serverID   string
	connection platform.APIConnection
	mu         sync.Mutex
}

func startAPIServer(socketPath, managerVersion string, owner *manager) (*apiServer, error) {
	listener, err := host.ListenAPISocket(socketPath)
	if err != nil {
		return nil, err
	}
	serverID, err := newAPIServerID()
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	return &apiServer{
		listener: listener, serverID: serverID, managerVersion: managerVersion, owner: owner,
		clients: make(map[uint64]platform.APIConnection), finished: make(chan struct{}),
	}, nil
}

func newAPIServerID() (string, error) {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err != nil {
		return "", fmt.Errorf("generate API server ID: %w", err)
	}
	return "srv_" + hex.EncodeToString(data), nil
}

// serveAPISocket is deliberately independent of reconciliation. Any listener,
// client, or request failure is logged and affects only this control plane.
func serveAPISocket(ctx context.Context, socketPath, managerVersion string, owner *manager) {
	server, err := startAPIServer(socketPath, managerVersion, owner)
	if err != nil {
		logf("API listener unavailable: %v", err)
		return
	}
	server.run(ctx)
}

func (server *apiServer) run(ctx context.Context) {
	defer close(server.finished)
	defer server.Close()
	go func() {
		select {
		case <-ctx.Done():
			_ = server.Close()
		case <-server.finished:
		}
	}()
	for {
		connection, err := server.listener.Accept()
		if err != nil {
			if !server.isClosed() {
				logf("API listener stopped unexpectedly: %v", err)
			}
			return
		}
		clientID, accepted := server.addClient(connection)
		if !accepted {
			_ = connection.Close()
			continue
		}
		go func() {
			defer server.removeClient(clientID)
			serveAPIClient(ctx, connection, server.serverID, server.managerVersion, server.owner)
		}()
	}
}

func (server *apiServer) addClient(connection platform.APIConnection) (uint64, bool) {
	server.mu.Lock()
	defer server.mu.Unlock()
	if server.closed || len(server.clients) >= apiMaxClients {
		return 0, false
	}
	server.nextID++
	server.clients[server.nextID] = connection
	return server.nextID, true
}

func (server *apiServer) removeClient(clientID uint64) {
	server.mu.Lock()
	delete(server.clients, clientID)
	server.mu.Unlock()
}

func (server *apiServer) isClosed() bool {
	server.mu.Lock()
	defer server.mu.Unlock()
	return server.closed
}

func (server *apiServer) Close() error {
	var closeErr error
	server.closeOnce.Do(func() {
		server.mu.Lock()
		server.closed = true
		connections := make([]platform.APIConnection, 0, len(server.clients))
		for _, connection := range server.clients {
			connections = append(connections, connection)
		}
		server.clients = make(map[uint64]platform.APIConnection)
		server.mu.Unlock()
		for _, connection := range connections {
			_ = connection.Close()
		}
		closeErr = server.listener.Close()
	})
	return closeErr
}

func serveAPIClient(serverContext context.Context, connection platform.APIConnection, serverID, managerVersion string, owner *manager) {
	defer connection.Close()
	clientContext, cancel := context.WithCancel(serverContext)
	defer cancel()
	reader := apiFrames(connection)
	writer := apiResponseWriter{connection: connection, serverID: serverID}
	helloComplete := false
	inFlight := make(map[string]struct{})
	var inFlightMu sync.Mutex
	semaphore := make(chan struct{}, apiMaxInFlight)

	for reader.Scan() {
		frame := reader.Bytes()
		if len(frame) == 0 {
			return
		}
		request, requestErr := parseAPIRequest(frame)
		if !helloComplete {
			if requestErr != nil {
				_ = writer.error(request.ID, *requestErr)
				return
			}
			if request.Method != "session.hello" {
				_ = writer.error(request.ID, apiError{Code: "invalid_request", Message: "session.hello must be the first request"})
				return
			}
			if err := handleSessionHello(request, &writer, serverID, managerVersion, owner.publicStateRevision.Load()); err != nil {
				_ = writer.error(request.ID, *err)
				return
			}
			helloComplete = true
			continue
		}
		if requestErr != nil {
			_ = writer.error(request.ID, *requestErr)
			continue
		}
		select {
		case semaphore <- struct{}{}:
		default:
			_ = writer.error(request.ID, apiError{Code: "resource_exhausted", Message: "too many in-flight requests"})
			continue
		}
		inFlightMu.Lock()
		if _, exists := inFlight[request.ID]; exists {
			inFlightMu.Unlock()
			<-semaphore
			_ = writer.error(request.ID, apiError{Code: "invalid_request", Message: "request ID is already in flight"})
			continue
		}
		inFlight[request.ID] = struct{}{}
		inFlightMu.Unlock()
		go func(request apiRequest) {
			defer func() {
				inFlightMu.Lock()
				delete(inFlight, request.ID)
				inFlightMu.Unlock()
				<-semaphore
			}()
			if request.Method == "session.hello" {
				_ = writer.error(request.ID, apiError{Code: "invalid_request", Message: "session.hello may only be sent once"})
				return
			}
			features := host.Features()
			known, available := apiMethodSupport(request.Method, features)
			if !known {
				_ = writer.error(request.ID, apiError{Code: "invalid_request", Message: "unknown API method"})
				return
			}
			if features.SharedSupervision && !available {
				_ = writer.error(request.ID, apiError{Code: "operation_unsupported", Message: "this operation requires a per-device keyboard backend"})
				return
			}
			requestContext, cancel := apiRequestContext(clientContext, request)
			defer cancel()
			if owner == nil {
				_ = writer.error(request.ID, apiError{Code: "internal", Message: "manager command owner is unavailable"})
				return
			}
			if request.Method == "validation.preview" {
				result := previewValidation(requestContext, owner, request.Params)
				if result.err != nil {
					_ = writer.error(request.ID, *result.err)
					return
				}
				_ = writer.result(request.ID, result.result)
				return
			}
			if kind := apiMethods[request.Method].mutation; kind == OperationApply || kind == OperationRollback {
				params, apiErr := parseConfigurationApplyParams(request.Method, request.Params)
				if apiErr != nil {
					_ = writer.error(request.ID, *apiErr)
					return
				}
				result := runIdempotentMutation(requestContext, owner, request, func(mutationContext context.Context, operationID string) commandResult {
					params.operationID = operationID
					return applyManagedConfiguration(mutationContext, owner, params)
				})
				if result.err != nil {
					_ = writer.error(request.ID, *result.err)
					return
				}
				_ = writer.result(request.ID, result.result)
				return
			}
			if request.Method == "configuration.adopt" {
				var params configurationAdoptParams
				if err := json.Unmarshal(request.Params, &params); err != nil || params.ConfigurationID == "" || params.ExpectedRevision == 0 {
					_ = writer.error(request.ID, apiError{Code: "invalid_request", Message: "configuration.adopt requires configuration_id and positive expected_revision"})
					return
				}
				result := runIdempotentMutation(requestContext, owner, request, func(mutationContext context.Context, operationID string) commandResult {
					params.operationID = operationID
					return adoptExternalConfiguration(mutationContext, owner, params)
				})
				if result.err != nil {
					_ = writer.error(request.ID, *result.err)
					return
				}
				_ = writer.result(request.ID, result.result)
				return
			}
			if request.Method == "events.subscribe" {
				params, err := parseEventCursor(request.Params)
				if err != nil {
					_ = writer.error(request.ID, apiError{Code: "invalid_request", Message: err.Error()})
					return
				}
				if params.AfterEventID != nil && params.AfterServerID != serverID {
					params.forceResync = true
				}
				result := owner.submitCommand(requestContext, func(_ context.Context, m *manager) commandResult {
					return commandResult{result: m.subscribeEvents(params), followUp: noFollowUp}
				})
				if result.err != nil {
					_ = writer.error(request.ID, *result.err)
					return
				}
				subscription, ok := result.result.(eventSubscription)
				if !ok {
					_ = writer.error(request.ID, apiError{Code: "internal", Message: "event subscription failed"})
					return
				}
				if err := writer.result(request.ID, eventSubscriptionResult{SubscriptionID: subscription.ID, ServerID: serverID, StateRevision: subscription.StateRevision, LatestEventID: subscription.LatestEventID}); err != nil {
					return
				}
				go forwardEventSubscription(clientContext, owner, &writer, subscription)
				return
			}
			if apiMethods[request.Method].mutation == OperationLifecycle {
				var enable configurationSetEnabledParams
				if request.Method == "configuration.set_enabled" {
					wire := struct {
						*configurationSetEnabledParams
						Enabled *bool `json:"enabled"`
					}{configurationSetEnabledParams: &enable}
					if err := json.Unmarshal(request.Params, &wire); err != nil || wire.Enabled == nil {
						_ = writer.error(request.ID, apiError{Code: "invalid_request", Message: "configuration.set_enabled requires a boolean enabled"})
						return
					}
					enable.Enabled = *wire.Enabled
				}
				result := runIdempotentMutation(requestContext, owner, request, func(mutationContext context.Context, operationID string) commandResult {
					return owner.submitCommand(mutationContext, func(commandContext context.Context, m *manager) commandResult {
						if request.Method == "configuration.set_enabled" {
							enable.operationID = operationID
							return m.setManagedConfigurationEnabled(commandContext, enable)
						}
						var params configurationDeleteParams
						if err := json.Unmarshal(request.Params, &params); err != nil {
							return commandResult{err: &apiError{Code: "invalid_request", Message: "invalid configuration.delete parameters"}}
						}
						params.operationID = operationID
						return m.deleteManagedConfiguration(commandContext, params)
					})
				})
				if result.err != nil {
					_ = writer.error(request.ID, *result.err)
				} else {
					_ = writer.result(request.ID, result.result)
				}
				return
			}
			result := owner.submitCommand(requestContext, func(_ context.Context, m *manager) commandResult {
				switch request.Method {
				case "manager.get":
					return commandResult{result: m.managerInfo(), followUp: noFollowUp}
				case "runtime.settings":
					return m.configureEngine(request.Params)
				case "runtime.control":
					return m.runtimeTarget(request.Params)
				case "snapshot.get":
					return commandResult{result: m.snapshot(), followUp: noFollowUp}
				case "device.get", "configuration.get", "configuration.model.get", "configuration.history":
					return m.getResource(request.Method, request.Params)
				case "device.list":
					m.refreshDevices()
					return commandResult{result: deviceListResult{Devices: m.deviceList()}}
				case "configuration.list":
					return commandResult{result: configurationListResult{Configurations: m.configurationList()}}
				case "configuration.content.get":
					var params configurationContentParams
					if err := json.Unmarshal(request.Params, &params); err != nil {
						return commandResult{err: &apiError{Code: "invalid_request", Message: "invalid configuration.content.get parameters"}}
					}
					return m.externalConfigurationContent(params)
				case "configuration.export":
					var params configurationExportParams
					if err := json.Unmarshal(request.Params, &params); err != nil {
						return commandResult{err: &apiError{Code: "invalid_request", Message: "invalid configuration.export parameters"}}
					}
					result := m.exportManagedConfiguration(params)
					result.followUp = noFollowUp
					return result
				case "device.identify.start":
					var params identifyStartParams
					if err := json.Unmarshal(request.Params, &params); err != nil {
						return commandResult{err: &apiError{Code: "invalid_request", Message: "invalid device.identify.start parameters"}}
					}
					return m.startIdentification(requestContext, params)
				case "device.identify.cancel":
					var params identifyCancelParams
					if err := json.Unmarshal(request.Params, &params); err != nil || params.OperationID == "" {
						return commandResult{err: &apiError{Code: "invalid_request", Message: "operation_id is required"}}
					}
					return m.cancelIdentificationOperation(params.OperationID)
				case "device.inputscan.get":
					var params inputScanParams
					if err := json.Unmarshal(request.Params, &params); err != nil {
						return commandResult{err: &apiError{Code: "invalid_request", Message: "invalid device.inputscan.get parameters"}}
					}
					return m.inputScan(requestContext, params)
				case "device.inputscan.probe":
					var params probeStartParams
					if err := json.Unmarshal(request.Params, &params); err != nil {
						return commandResult{err: &apiError{Code: "invalid_request", Message: "invalid device.inputscan.probe parameters"}}
					}
					return m.startProbe(requestContext, params)
				case "device.inputscan.cancel":
					var params identifyCancelParams
					if err := json.Unmarshal(request.Params, &params); err != nil || params.OperationID == "" {
						return commandResult{err: &apiError{Code: "invalid_request", Message: "operation_id is required"}}
					}
					return m.cancelProbeOperation(params.OperationID)
				case "operation.list":
					return commandResult{result: map[string][]Operation{"operations": m.operationList()}, followUp: noFollowUp}
				case "operation.get", "operation.cancel":
					var params identifyCancelParams
					if err := json.Unmarshal(request.Params, &params); err != nil || params.OperationID == "" {
						return commandResult{err: &apiError{Code: "invalid_request", Message: "operation_id is required"}}
					}
					if request.Method == "operation.cancel" {
						if m.operations[params.OperationID].Kind == OperationProbe {
							return m.cancelProbeOperation(params.OperationID)
						}
						return m.cancelIdentificationOperation(params.OperationID)
					}
					result := m.identificationOperation(params.OperationID)
					result.followUp = noFollowUp
					return result
				default:
					return commandResult{err: &apiError{Code: "unsupported_capability", Message: "method is not implemented by this manager"}}
				}
			})
			if result.err != nil {
				_ = writer.error(request.ID, *result.err)
				return
			}
			switch request.Method {
			case "runtime.settings":
				if reply, ok := result.result.(chan commandResult); ok {
					select {
					case result = <-reply:
					case <-requestContext.Done():
						result = commandResult{err: &apiError{Code: "deadline_exceeded", Message: "check settings after activation completes"}}
					}
					if result.err != nil {
						_ = writer.error(request.ID, *result.err)
						return
					}
				}
			case "runtime.control":
				result = result.result.(runtimeTarget).execute(requestContext)
				if result.err != nil {
					_ = writer.error(request.ID, *result.err)
					return
				}
			case "manager.get":
				if info, ok := result.result.(ManagerInfo); ok {
					info.ManagerVersion = managerVersion
					info.ServerID = serverID
					info.EventCursor.ServerID = serverID
					info.EventCursor.Cursor = resumeToken(serverID, info.EventCursor.EventID)
					result.result = info
				}
			case "snapshot.get":
				if snapshot, ok := result.result.(Snapshot); ok {
					snapshot.EventCursor.ServerID = serverID
					snapshot.EventCursor.Cursor = resumeToken(serverID, snapshot.EventCursor.EventID)
					result.result = snapshot
				}
			}
			_ = writer.result(request.ID, result.result)
		}(request)
	}
}

func parseEventCursor(raw json.RawMessage) (eventsSubscribeParams, error) {
	// Only omission of both fields means live-only. Explicit null must not
	// silently turn a replay request into a live subscription.
	var cursor struct {
		Token  json.RawMessage `json:"cursor"`
		Event  json.RawMessage `json:"after_event_id"`
		Server json.RawMessage `json:"after_server_id"`
	}
	var params eventsSubscribeParams
	if err := json.Unmarshal(raw, &cursor); err != nil {
		return params, fmt.Errorf("invalid events.subscribe parameters")
	}
	if cursor.Token != nil {
		var token string
		if cursor.Event != nil || cursor.Server != nil || json.Unmarshal(cursor.Token, &token) != nil {
			return params, fmt.Errorf("cursor must be supplied alone")
		}
		return decodeCursor(token)
	}
	if cursor.Event == nil && cursor.Server == nil {
		return params, nil
	}
	if json.Unmarshal(cursor.Event, &params.AfterEventID) != nil || params.AfterEventID == nil ||
		json.Unmarshal(cursor.Server, &params.AfterServerID) != nil || strings.TrimSpace(params.AfterServerID) == "" {
		return params, fmt.Errorf("resuming events requires both after_event_id and a non-empty after_server_id")
	}
	return params, nil
}

func parseConfigurationApplyParams(method string, raw json.RawMessage) (configurationApplyParams, *apiError) {
	if method == "configuration.rollback" {
		var r rollbackParams
		if json.Unmarshal(raw, &r) != nil || r.ConfigurationID == "" || r.ExpectedRevision == 0 || r.TargetRevision == 0 {
			return configurationApplyParams{}, &apiError{Code: "invalid_request", Message: "configuration_id, positive expected_revision and target_revision are required"}
		}
		return configurationApplyParams{ConfigurationID: r.ConfigurationID, ExpectedRevision: &r.ExpectedRevision, operationKind: OperationRollback, rollbackTarget: r.TargetRevision}, nil
	}
	var params configurationApplyParams
	if err := json.Unmarshal(raw, &params); err != nil {
		return configurationApplyParams{}, &apiError{Code: "invalid_request", Message: "invalid " + method + " parameters"}
	}
	switch method {
	case "configuration.create":
		if params.ConfigurationID != "" || params.ExpectedRevision != nil {
			return configurationApplyParams{}, &apiError{Code: "invalid_request", Message: "configuration.create accepts name and model only"}
		}
	case "configuration.update":
		if params.ConfigurationID == "" || params.ExpectedRevision == nil {
			return configurationApplyParams{}, &apiError{Code: "invalid_request", Message: "configuration.update requires configuration_id and expected_revision"}
		}
	}
	return params, nil
}

func apiRequestContext(parent context.Context, request apiRequest) (context.Context, context.CancelFunc) {
	deadline := apiDefaultDeadline
	if request.DeadlineMS != nil {
		deadline = time.Duration(*request.DeadlineMS) * time.Millisecond
	}
	return context.WithTimeout(parent, deadline)
}

func apiFrames(r io.Reader) *bufio.Scanner {
	// Most sessions send only small requests. Grow to the protocol limit
	// (including the delimiter) only when a large frame arrives.
	scanner := bufio.NewScanner(r)
	scanner.Buffer(nil, apiFrameLimit+1)
	scanner.Split(func(data []byte, _ bool) (int, []byte, error) {
		// Require a newline even at EOF: never dispatch a partial request.
		return bufio.ScanLines(data, false)
	})
	return scanner
}

func parseAPIRequest(frame []byte) (apiRequest, *apiError) {
	var request apiRequest
	if err := json.Unmarshal(frame, &request); err != nil {
		return apiRequest{}, &apiError{Code: "invalid_request", Message: "request must be a JSON object"}
	}
	if request.Type != "request" || request.ID == "" || request.Method == "" || len(request.Params) == 0 || !isJSONObject(request.Params) {
		return request, &apiError{Code: "invalid_request", Message: "request requires type, id, method, and object params"}
	}
	if len(request.ID) > 128 || len(request.Method) > 128 {
		return request, &apiError{Code: "invalid_request", Message: "request id and method must be at most 128 bytes"}
	}
	if request.DeadlineMS != nil && (*request.DeadlineMS <= 0 || *request.DeadlineMS > int(apiDefaultDeadline/time.Millisecond)) {
		return request, &apiError{Code: "invalid_request", Message: "deadline_ms must be positive and no more than 30000"}
	}
	return request, nil
}

func isJSONObject(data json.RawMessage) bool {
	data = json.RawMessage(bytesTrimSpace(data))
	return len(data) >= 2 && data[0] == '{' && data[len(data)-1] == '}'
}

func bytesTrimSpace(data []byte) []byte {
	for len(data) > 0 && (data[0] == ' ' || data[0] == '\t' || data[0] == '\r' || data[0] == '\n') {
		data = data[1:]
	}
	for len(data) > 0 && (data[len(data)-1] == ' ' || data[len(data)-1] == '\t' || data[len(data)-1] == '\r' || data[len(data)-1] == '\n') {
		data = data[:len(data)-1]
	}
	return data
}

func handleSessionHello(request apiRequest, writer *apiResponseWriter, serverID, managerVersion string, stateRevision uint64) *apiError {
	var params struct {
		SupportedVersions []int `json:"supported_versions"`
	}
	if err := json.Unmarshal(request.Params, &params); err != nil {
		return &apiError{Code: "invalid_request", Message: "invalid session.hello parameters"}
	}
	for _, version := range params.SupportedVersions {
		if version == 1 {
			return writeAPIResult(writer, request.ID, map[string]any{
				"selected_version": 1,
				"server_id":        serverID,
				"manager_version":  managerVersion,
				"state_revision":   stateRevision,
			})
		}
	}
	return &apiError{Code: "unsupported_version", Message: "no supported API version was offered"}
}

// A non-empty mutation kind requires a durable idempotency key. Feature
// predicates apply only to shared capture backends.
type apiMethod struct {
	available func(platform.Features) bool
	mutation  OperationKind
}

var apiMethods = func() map[string]apiMethod {
	render := func(f platform.Features) bool { return f.Rendering }
	identify := func(f platform.Features) bool { return f.Identification }
	scan := func(f platform.Features) bool { return f.InputScan }
	return map[string]apiMethod{
		"runtime.settings": {},
		"runtime.control":  {},
		"manager.get":      {}, "snapshot.get": {}, "events.subscribe": {}, "operation.get": {}, "operation.list": {}, "operation.cancel": {},
		"device.get": {}, "configuration.get": {}, "device.list": {}, "configuration.list": {}, "configuration.content.get": {},
		"configuration.rollback": {render, OperationRollback}, "configuration.history": {available: render}, "configuration.model.get": {available: render}, "configuration.export": {available: render},
		"configuration.apply": {render, OperationApply}, "configuration.create": {render, OperationApply}, "configuration.update": {render, OperationApply},
		"configuration.set_enabled": {render, OperationLifecycle}, "configuration.delete": {render, OperationLifecycle},
		"configuration.adopt":   {func(f platform.Features) bool { return f.Adoption }, OperationAdopt},
		"validation.preview":    {available: func(f platform.Features) bool { return f.Validation }},
		"device.identify.start": {available: identify}, "device.identify.cancel": {available: identify},
		"device.inputscan.get": {available: scan}, "device.inputscan.probe": {available: scan}, "device.inputscan.cancel": {available: scan},
	}
}()

func apiMethodSupport(method string, features platform.Features) (known, shared bool) {
	entry, known := apiMethods[method]
	return known, known && (entry.available == nil || entry.available(features))
}

func writeAPIResult(writer *apiResponseWriter, id string, result any) *apiError {
	if err := writer.result(id, result); err != nil {
		return &apiError{Code: "internal", Message: "failed to write API response"}
	}
	return nil
}

func (writer *apiResponseWriter) result(id string, result any) error {
	return writer.write(apiResponse{Type: "response", ID: id, Result: result})
}

func (writer *apiResponseWriter) error(id string, apiErr apiError) error {
	switch apiErr.Code {
	case "temporary_unavailable", "resource_exhausted", "deadline_exceeded":
		apiErr.Retryable = true
		apiErr.Remediation = "Check manager status before retrying. Reuse the same key for a durable mutation."
	case "not_found":
		apiErr.Remediation = "Refresh the inventory and check the resource ID."
	}
	return writer.write(apiResponse{Type: "response", ID: id, Error: &apiErr})
}

func (writer *apiResponseWriter) event(event Event) error {
	if event.Type != EventManagerResyncRequired {
		event.Cursor = resumeToken(writer.serverID, event.EventID)
	}
	return writer.writeValue(struct {
		Type string `json:"type"`
		Event
	}{Type: "event", Event: event})
}

func (writer *apiResponseWriter) write(response apiResponse) error {
	return writer.writeValue(response)
}

func (writer *apiResponseWriter) writeValue(value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	writer.mu.Lock()
	defer writer.mu.Unlock()
	_, err = writer.connection.Write(append(data, '\n'))
	return err
}

func forwardEventSubscription(ctx context.Context, owner *manager, writer *apiResponseWriter, subscription eventSubscription) {
	defer func() {
		if owner == nil || subscription.ID == 0 {
			return
		}
		cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = owner.submitCommand(cleanup, func(_ context.Context, m *manager) commandResult {
			m.unsubscribeEvents(subscription.ID)
			return commandResult{followUp: noFollowUp}
		})
	}()
	if subscription.ResyncNeeded {
		_ = writer.event(subscription.ResyncEvent)
		return
	}
	for _, event := range subscription.Replay {
		if writer.event(event) != nil {
			return
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case event := <-subscription.Resync:
			_ = writer.event(event)
			return
		case event, open := <-subscription.Events:
			if !open {
				return
			}
			if writer.event(event) != nil {
				return
			}
		}
	}
}

var _ io.Closer = (*apiServer)(nil)
