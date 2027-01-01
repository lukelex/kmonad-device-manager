package manager

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/lukelex/kmonad-device-manager/internal/platform"
)

func managerCLI(arguments []string, jsonOutput bool) int {
	if len(arguments) != 1 || arguments[0] != "get" {
		writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "manager requires get")
		return 2
	}
	data, apiErr, err := requestManagerAPI("manager.get", struct{}{})
	if clientFailed(jsonOutput, apiErr, err) {
		return 1
	}
	var info ManagerInfo
	if err := json.Unmarshal(data, &info); err != nil {
		writeCLIError(os.Stderr, jsonOutput, "invalid_response", "manager returned invalid metadata")
		return 1
	}
	if jsonOutput {
		if err := json.NewEncoder(os.Stdout).Encode(info); err != nil {
			writeCLIError(os.Stderr, true, "output_failed", err.Error())
			return 1
		}
		return 0
	}
	fmt.Printf("SERVER: %s\nVERSION: %s\nPLATFORM: %s\nBACKEND: %s\nREVISION: %d\nHEALTHY: %t\n", info.ServerID, info.ManagerVersion, info.Platform, info.Backend, info.StateRevision, info.Health.Healthy)
	return 0
}

func snapshotCLI(arguments []string, jsonOutput bool) int {
	if len(arguments) != 0 {
		writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "snapshot does not accept arguments")
		return 2
	}
	data, apiErr, err := requestManagerAPI("snapshot.get", struct{}{})
	if clientFailed(jsonOutput, apiErr, err) {
		return 1
	}
	var snapshot Snapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		writeCLIError(os.Stderr, jsonOutput, "invalid_response", "manager returned an invalid snapshot")
		return 1
	}
	if jsonOutput {
		if err := json.NewEncoder(os.Stdout).Encode(snapshot); err != nil {
			writeCLIError(os.Stderr, true, "output_failed", err.Error())
			return 1
		}
		return 0
	}
	fmt.Printf("REVISION: %d\nHEALTHY: %t\nDEVICES: %d\nCONFIGURATIONS: %d\nOPERATIONS: %d\n", snapshot.StateRevision, snapshot.Health.Healthy, len(snapshot.Devices), len(snapshot.Configurations), len(snapshot.Operations))
	printRuntime(snapshot.Runtime)
	for name, summary := range snapshot.Typing {
		fmt.Printf("%q %s\n", name, summary.dashboard())
	}
	return 0
}

func eventsCLI(ctx context.Context, arguments []string, jsonOutput bool) int {
	if len(arguments) == 0 || arguments[0] != "subscribe" || len(arguments)%2 == 0 {
		writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "events requires subscribe with optional --after EVENT_ID and --server SERVER_ID")
		return 2
	}
	params := eventsSubscribeParams{}
	for index := 1; index < len(arguments); index += 2 {
		switch arguments[index] {
		case "--cursor":
			decoded, err := decodeCursor(arguments[index+1])
			if len(arguments) != 3 || err != nil {
				return usageFailure(jsonOutput, "provide one valid --cursor without --after or --server")
			}
			params = decoded
		case "--after":
			if params.AfterEventID != nil {
				writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "--after may only be specified once")
				return 2
			}
			after, err := strconv.ParseUint(arguments[index+1], 10, 64)
			if err != nil {
				writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "EVENT_ID must be a non-negative integer")
				return 2
			}
			params.AfterEventID = &after
		case "--server":
			if params.AfterServerID != "" || strings.TrimSpace(arguments[index+1]) == "" {
				writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "--server requires one server ID")
				return 2
			}
			params.AfterServerID = arguments[index+1]
		default:
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "use --cursor CURSOR or --after EVENT_ID with --server SERVER_ID")
			return 2
		}
	}
	if (params.AfterEventID != nil) != (params.AfterServerID != "") {
		writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "--after and --server must be supplied together")
		return 2
	}
	session, apiErr, err := openManagerSessionContext(ctx)
	if clientFailed(jsonOutput, apiErr, err) {
		return 1
	}
	defer session.Close()
	stop := context.AfterFunc(ctx, func() { session.Close() })
	defer stop()
	_, apiErr, err = session.call("events.subscribe", params, "")
	if clientFailed(jsonOutput, apiErr, err) {
		return 1
	}
	for {
		event, err := readAPIClientEvent(session.reader)
		if err == io.EOF || ctx.Err() != nil {
			return 0
		}
		if err != nil {
			writeCLIError(os.Stderr, jsonOutput, "manager_unavailable", err.Error())
			return 1
		}
		if jsonOutput {
			if err := json.NewEncoder(os.Stdout).Encode(event); err != nil {
				writeCLIError(os.Stderr, true, "output_failed", err.Error())
				return 1
			}
		} else {
			fmt.Printf("%d\t%d\t%s\t%s\t%s\n", event.EventID, event.StateRevision, event.Type, event.ReasonCode, event.Resource.ID)
		}
		if event.Type == EventManagerResyncRequired {
			return 0
		}
	}
}

func readAPIClientEvent(reader *bufio.Reader) (Event, error) {
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return Event{}, err
	}
	var frame struct {
		Type string `json:"type"`
		Event
	}
	if err := json.Unmarshal(line, &frame); err != nil {
		return Event{}, fmt.Errorf("decode manager event: %w", err)
	}
	if frame.Type != "event" {
		return Event{}, fmt.Errorf("expected manager event")
	}
	return frame.Event, nil
}

func identifyCLI(ctx context.Context, wait bool, arguments []string, jsonOutput bool) int {
	if len(arguments) == 0 {
		writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "identify requires start, status, or cancel")
		return 2
	}
	var method string
	var params any
	switch arguments[0] {
	case "start":
		if len(arguments) != 2 && len(arguments) != 4 {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "identify start requires DEVICE_ID and an optional --timeout SECONDS")
			return 2
		}
		start := identifyStartParams{DeviceID: arguments[1]}
		if len(arguments) == 4 {
			if arguments[2] != "--timeout" {
				writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "identify start accepts only --timeout SECONDS")
				return 2
			}
			seconds, err := strconv.Atoi(arguments[3])
			if err != nil || seconds < 1 || seconds > 30 {
				writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "--timeout must be an integer from 1 through 30")
				return 2
			}
			start.TimeoutMS = seconds * 1000
		}
		method, params = "device.identify.start", start
	case "status":
		if len(arguments) != 2 {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "identify status requires OPERATION_ID")
			return 2
		}
		method, params = "operation.get", identifyCancelParams{OperationID: arguments[1]}
	case "cancel":
		if len(arguments) != 2 {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "identify cancel requires OPERATION_ID")
			return 2
		}
		method, params = "device.identify.cancel", identifyCancelParams{OperationID: arguments[1]}
	default:
		writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "identify requires start, status, or cancel")
		return 2
	}
	operation, apiErr, err := requestOperation(method, params)
	if clientFailed(jsonOutput, apiErr, err) {
		return 1
	}
	if wait {
		return awaitOperation(ctx, operation.ID, 35*time.Second, jsonOutput)
	}
	return writeOperationCLI(operation, jsonOutput)
}

// writeOperationCLI prints an API operation for both streaming modes.
func writeOperationCLI(operation Operation, jsonOutput bool) int {
	if jsonOutput {
		if err := json.NewEncoder(os.Stdout).Encode(map[string]Operation{"operation": operation}); err != nil {
			writeCLIError(os.Stderr, true, "output_failed", err.Error())
			return 1
		}
		return 0
	}
	fmt.Printf("ID: %s\nSTATE: %s\nREASON CODE: %s\nREASON: %s\n", operation.ID, operation.State, operation.ReasonCode, operation.Reason)
	return 0
}

func inputScanCLI(ctx context.Context, wait bool, arguments []string, jsonOutput bool) int {
	if len(arguments) == 0 {
		writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "inputscan requires get, probe, status, or cancel")
		return 2
	}
	switch arguments[0] {
	case "get":
		if len(arguments) != 2 {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "inputscan get requires DEVICE_ID")
			return 2
		}
		data, apiErr, err := requestManagerAPI("device.inputscan.get", inputScanParams{DeviceID: arguments[1]})
		if clientFailed(jsonOutput, apiErr, err) {
			return 1
		}
		var result struct {
			InputScan InputScan `json:"inputscan"`
		}
		if err := json.Unmarshal(data, &result); err != nil {
			writeCLIError(os.Stderr, jsonOutput, "invalid_response", "manager returned an invalid input scan")
			return 1
		}
		if jsonOutput {
			if err := json.NewEncoder(os.Stdout).Encode(result.InputScan); err != nil {
				writeCLIError(os.Stderr, true, "output_failed", err.Error())
				return 1
			}
			return 0
		}
		fmt.Printf("DEVICE: %s\nTOKEN NAMESPACE: %s\nKEYS: %s\nUNMAPPED: %d\nGENERATION: %d\nDIGEST: %s\nOBSERVED: %s\n",
			result.InputScan.DeviceID, result.InputScan.TokenNamespace, strings.Join(result.InputScan.Keys, " "),
			result.InputScan.UnmappedCount, result.InputScan.Generation, result.InputScan.Digest,
			result.InputScan.ObservedAt.Format(time.RFC3339))
		return 0
	case "probe":
		start := probeStartParams{}
		switch len(arguments) {
		case 3:
			start.DeviceID, start.Token = arguments[1], arguments[2]
		case 5:
			if arguments[3] != "--timeout" {
				writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "inputscan probe accepts only --timeout SECONDS")
				return 2
			}
			seconds, err := strconv.Atoi(arguments[4])
			if err != nil || seconds < 1 || seconds > 30 {
				writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "--timeout must be an integer from 1 through 30")
				return 2
			}
			start.DeviceID, start.Token = arguments[1], arguments[2]
			start.TimeoutMS = seconds * 1000
		default:
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "inputscan probe requires DEVICE_ID TOKEN and an optional --timeout SECONDS")
			return 2
		}
		operation, apiErr, err := requestOperation("device.inputscan.probe", start)
		if clientFailed(jsonOutput, apiErr, err) {
			return 1
		}
		if wait {
			return awaitOperation(ctx, operation.ID, 35*time.Second, jsonOutput)
		}
		return writeOperationCLI(operation, jsonOutput)
	case "status":
		if len(arguments) != 2 {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "inputscan status requires OPERATION_ID")
			return 2
		}
		operation, apiErr, err := requestOperation("operation.get", identifyCancelParams{OperationID: arguments[1]})
		if clientFailed(jsonOutput, apiErr, err) {
			return 1
		}
		return writeOperationCLI(operation, jsonOutput)
	case "cancel":
		if len(arguments) != 2 {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "inputscan cancel requires OPERATION_ID")
			return 2
		}
		operation, apiErr, err := requestOperation("device.inputscan.cancel", identifyCancelParams{OperationID: arguments[1]})
		if clientFailed(jsonOutput, apiErr, err) {
			return 1
		}
		return writeOperationCLI(operation, jsonOutput)
	default:
		writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "inputscan requires get, probe, status, or cancel")
		return 2
	}
}

func requestOperation(method string, params any, key ...string) (Operation, *apiError, error) {
	selected := ""
	if len(key) != 0 {
		selected = key[0]
	}
	data, apiErr, err := requestManagerAPIWithKey(method, params, selected)
	if err != nil || apiErr != nil {
		return Operation{}, apiErr, err
	}
	var result struct {
		Operation Operation `json:"operation"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return Operation{}, nil, fmt.Errorf("decode API operation: %w", err)
	}
	if result.Operation.ID == "" {
		return Operation{}, nil, fmt.Errorf("manager API returned no operation")
	}
	return result.Operation, nil, nil
}

func requestManagerAPI(method string, params any) (json.RawMessage, *apiError, error) {
	return requestManagerAPIWithKey(method, params, "")
}

func requestManagerAPIWithKey(method string, params any, key string) (json.RawMessage, *apiError, error) {
	session, apiErr, err := openManagerSession()
	if err != nil || apiErr != nil {
		return nil, apiErr, err
	}
	defer session.Close()
	return session.call(method, params, key)
}

type managerSession struct {
	platform.APIConnection
	reader *bufio.Reader
}

func openManagerSession() (*managerSession, *apiError, error) {
	return openManagerSessionContext(context.Background())
}
func openManagerSessionContext(ctx context.Context) (*managerSession, *apiError, error) {
	path, err := host.APISocketPath()
	if err != nil {
		return nil, nil, fmt.Errorf("cannot locate manager API: %w", err)
	}
	connection, err := host.DialAPISocket(path)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot connect to manager API: %w", err)
	}
	if err := connection.SetDeadline(time.Now().Add(apiDefaultDeadline + time.Second)); err != nil {
		connection.Close()
		return nil, nil, err
	}
	stop := context.AfterFunc(ctx, func() { connection.Close() })
	defer stop()
	session := &managerSession{connection, bufio.NewReader(connection)}
	data, apiErr, err := session.call("session.hello", map[string][]int{"supported_versions": {1}}, "")
	if err != nil || apiErr != nil {
		connection.Close()
		return nil, apiErr, err
	}
	var hello struct {
		Version int `json:"selected_version"`
	}
	if json.Unmarshal(data, &hello) != nil || hello.Version != 1 {
		connection.Close()
		return nil, nil, fmt.Errorf("invalid manager protocol version")
	}
	return session, nil, nil
}
func (session *managerSession) call(method string, params any, key string) (json.RawMessage, *apiError, error) {
	encoded, err := json.Marshal(params)
	if err != nil {
		return nil, nil, fmt.Errorf("encode API parameters: %w", err)
	}
	request := apiRequest{Type: "request", ID: method, Method: method, Params: encoded}
	if isIdempotentMutationMethod(method) {
		request.IdempotencyKey = key
		if key == "" {
			request.IdempotencyKey, err = newOperationID()
			if err != nil {
				return nil, nil, fmt.Errorf("generate mutation idempotency key: %w", err)
			}
		}
	}
	if err := writeAPIClientRequest(session, request); err != nil {
		return nil, nil, err
	}
	response, err := readAPIClientResponse(session.reader, request.ID)
	if err != nil {
		return nil, nil, err
	}
	if response.Error != nil {
		return nil, response.Error, nil
	}
	if method == "events.subscribe" {
		if err := session.SetDeadline(time.Time{}); err != nil {
			return nil, nil, err
		}
	}
	return response.Result, nil, nil
}

func validateCLI(arguments []string, jsonOutput bool) int {
	if len(arguments) != 2 || (arguments[0] != "model" && arguments[0] != "file") {
		writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "validate requires model MODEL_FILE or file KBD_FILE")
		return 2
	}
	limit := loadSettings().maxConfigBytes
	if limit <= 0 {
		limit = defaultMaxConfigBytes
	}
	data, err := readCandidate(arguments[1], limit)
	if err != nil {
		writeCLIError(os.Stderr, jsonOutput, "candidate_unreadable", err.Error())
		return 1
	}
	params := validationPreviewParams{}
	if arguments[0] == "model" {
		var model ManagedConfigurationModel
		if err := json.Unmarshal(data, &model); err != nil {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "MODEL_FILE must contain a managed configuration JSON object")
			return 2
		}
		params.Model = &model
	} else {
		content := string(data)
		params.Content = &content
	}
	data, apiErr, err := requestManagerAPI("validation.preview", params)
	if clientFailed(jsonOutput, apiErr, err) {
		return 1
	}
	var result struct {
		Validation ValidationResult `json:"validation"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		writeCLIError(os.Stderr, jsonOutput, "invalid_response", "manager returned an invalid validation result")
		return 1
	}
	if jsonOutput {
		if err := json.NewEncoder(os.Stdout).Encode(map[string]ValidationResult{"validation": result.Validation}); err != nil {
			writeCLIError(os.Stderr, true, "output_failed", err.Error())
			return 1
		}
		return outcomeExit(result.Validation.Outcome == ValidationValid)
	}
	fmt.Printf("OUTCOME: %s\nREASON CODE: %s\nREASON: %s\n", result.Validation.Outcome, result.Validation.ReasonCode, result.Validation.Reason)
	for _, diagnostic := range result.Validation.Diagnostics {
		fmt.Printf("%s: %s\n", diagnostic.Severity, diagnostic.Summary)
	}
	return outcomeExit(result.Validation.Outcome == ValidationValid)
}

func applyCLI(arguments []string, jsonOutput bool, key ...string) int {
	if len(arguments) < 1 {
		writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "apply requires MODEL_FILE and --name NAME for a new configuration")
		return 2
	}
	var name, id, revision string
	seen := map[string]bool{}

	for index := 1; index < len(arguments); index += 2 {
		if index+1 >= len(arguments) {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "apply options require a value")
			return 2
		}
		option, value := arguments[index], arguments[index+1]
		if seen[option] || value == "" {
			return usageFailure(jsonOutput, "apply options require one nonempty value")
		}
		seen[option] = true
		switch option {
		case "--name":
			name = value
		case "--id":
			id = value
		case "--revision":
			revision = value
		default:
			return usageFailure(jsonOutput, "unknown apply option")
		}
	}
	if id == "" && revision == "" && name != "" {
		return runConfig([]string{"create", arguments[0], "--name", name}, jsonOutput, true, key...)
	}
	if id == "" || revision == "" {
		return usageFailure(jsonOutput, "apply requires --name for create or --id and --revision for update")
	}
	args := []string{"update", id, revision, arguments[0]}
	if name != "" {
		args = append(args, "--name", name)
	}
	return runConfig(args, jsonOutput, true, key...)
}

func configCLI(arguments []string, jsonOutput bool, key ...string) int {
	return runConfig(positionalRevision(arguments), jsonOutput, false, key...)
}
func runConfig(arguments []string, jsonOutput, applyAlias bool, key ...string) int {
	if len(arguments) == 0 {
		writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "config requires list, create, update, enable, disable, delete, or adopt")
		return 2
	}
	if arguments[0] == "history" {
		return historyCLI(arguments, jsonOutput)
	}
	if arguments[0] == "diff" {
		return diffCLI(arguments, jsonOutput)
	}
	if arguments[0] == "model" {
		return modelCLI(arguments, jsonOutput)
	}
	if arguments[0] == "list" {
		if len(arguments) != 1 {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "config list does not accept arguments")
			return 2
		}
		return listConfigurationsCLI(jsonOutput)
	}
	if arguments[0] == "read" || arguments[0] == "export" {
		return configurationContentCLI(arguments, jsonOutput)
	}
	var method string
	var params any
	switch arguments[0] {
	case "create":
		if len(arguments) != 4 || arguments[2] != "--name" {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "config create requires MODEL_FILE --name NAME")
			return 2
		}
		model, code := readManagedModelCLI(arguments[1], jsonOutput)
		if code != 0 {
			return code
		}
		method, params = "configuration.create", configurationApplyParams{Name: arguments[3], Model: model}
	case "update":
		if len(arguments) != 4 && (len(arguments) != 6 || arguments[4] != "--name") {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "config update requires CONFIGURATION_ID REVISION MODEL_FILE and an optional --name NAME")
			return 2
		}
		revision, err := strconv.ParseUint(arguments[2], 10, 64)
		if err != nil || revision == 0 {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "REVISION must be a positive integer")
			return 2
		}
		model, code := readManagedModelCLI(arguments[3], jsonOutput)
		if code != 0 {
			return code
		}
		update := configurationApplyParams{ConfigurationID: arguments[1], ExpectedRevision: &revision, Model: model}
		if len(arguments) == 6 {
			update.Name = arguments[5]
		}
		method, params = "configuration.update", update
	case "enable", "disable", "delete":
		if len(arguments) != 3 {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "config "+arguments[0]+" requires CONFIGURATION_ID REVISION")
			return 2
		}
		revision, err := strconv.ParseUint(arguments[2], 10, 64)
		if err != nil || revision == 0 {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "REVISION must be a positive integer")
			return 2
		}
		if arguments[0] == "delete" {
			method, params = "configuration.delete", configurationDeleteParams{ConfigurationID: arguments[1], ExpectedRevision: revision}
		} else {
			method, params = "configuration.set_enabled", configurationSetEnabledParams{ConfigurationID: arguments[1], ExpectedRevision: revision, Enabled: arguments[0] == "enable"}
		}
	case "rollback":
		if len(arguments) != 6 || arguments[2] != "--to" || arguments[4] != "--revision" {
			return usageFailure(jsonOutput, "config rollback requires CONFIGURATION_ID --to TARGET --revision REVISION")
		}
		target, e1 := strconv.ParseUint(arguments[3], 10, 64)
		expected, e2 := strconv.ParseUint(arguments[5], 10, 64)
		if e1 != nil || e2 != nil || target == 0 || expected == 0 {
			return usageFailure(jsonOutput, "rollback revisions must be positive integers")
		}
		method, params = "configuration.rollback", rollbackParams{arguments[1], expected, target}
	case "adopt":
		if len(arguments) != 3 && (len(arguments) != 5 || arguments[3] != "--name") {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "config adopt requires EXTERNAL_CONFIGURATION_ID CONTENT_REVISION and an optional --name NAME")
			return 2
		}
		revision, err := strconv.ParseUint(arguments[2], 10, 64)
		if err != nil || revision == 0 {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "CONTENT_REVISION must be a positive integer")
			return 2
		}
		adopt := configurationAdoptParams{ConfigurationID: arguments[1], ExpectedRevision: revision}
		if len(arguments) == 5 {
			adopt.Name = arguments[4]
		}
		method, params = "configuration.adopt", adopt
	default:
		writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "config requires list, create, update, enable, disable, delete, or adopt")
		return 2
	}
	// Preserve the method in existing durable retry fingerprints.
	if applyAlias {
		method = "configuration.apply"
	}
	operation, apiErr, err := requestOperation(method, params, key...)
	if clientFailed(jsonOutput, apiErr, err) {
		return 1
	}
	if jsonOutput {
		if err := json.NewEncoder(os.Stdout).Encode(map[string]Operation{"operation": operation}); err != nil {
			writeCLIError(os.Stderr, true, "output_failed", err.Error())
			return 1
		}
		return outcomeExit(operation.State == OperationSucceeded)
	}
	fmt.Printf("ID: %s\nSTATE: %s\nCONFIGURATION: %s\nREVISION: %d\nREASON CODE: %s\nREASON: %s\n", operation.ID, operation.State, operation.Resource.ID, operation.ConfigurationRevision, operation.ReasonCode, operation.Reason)
	return outcomeExit(operation.State == OperationSucceeded)
}

func configurationContentCLI(arguments []string, jsonOutput bool) int {
	if len(arguments) != 3 {
		writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "config read requires EXTERNAL_CONFIGURATION_ID REVISION; config export requires CONFIGURATION_ID manager_rendered_kbd")
		return 2
	}
	method := "configuration.content.get"
	params := any(nil)
	if arguments[0] == "read" {
		revision, err := strconv.ParseUint(arguments[2], 10, 64)
		if err != nil || revision == 0 {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "REVISION must be a positive integer")
			return 2
		}
		params = configurationContentParams{ConfigurationID: arguments[1], ExpectedRevision: revision}
	} else {
		method = "configuration.export"
		if arguments[2] != managerRenderedKBDFormat {
			writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "export format must be manager_rendered_kbd")
			return 2
		}
		params = configurationExportParams{ConfigurationID: arguments[1], Format: arguments[2]}
	}
	data, apiErr, err := requestManagerAPI(method, params)
	if clientFailed(jsonOutput, apiErr, err) {
		return 1
	}
	if jsonOutput {
		fmt.Println(string(data))
		return 0
	}
	var result struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		writeCLIError(os.Stderr, false, "invalid_response", "manager returned invalid configuration content")
		return 1
	}
	fmt.Print(result.Content)
	return 0
}

func listConfigurationsCLI(jsonOutput bool) int {
	data, apiErr, err := requestManagerAPI("configuration.list", map[string]any{})
	if clientFailed(jsonOutput, apiErr, err) {
		return 1
	}
	var result struct {
		Configurations []Configuration `json:"configurations"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		writeCLIError(os.Stderr, jsonOutput, "invalid_response", "manager returned an invalid configuration list")
		return 1
	}
	if jsonOutput {
		if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
			writeCLIError(os.Stderr, true, "output_failed", err.Error())
			return 1
		}
		return 0
	}
	for _, configuration := range result.Configurations {
		fmt.Printf("%s\t%s\t%s\t%s\tenabled=%t\tdesired_revision=%d\tactive_revision=%d", configuration.ID, configuration.Ownership, configuration.Runtime.Phase, configuration.Runtime.ReasonCode, configuration.Enabled, configuration.DesiredRevision, configuration.ActiveRevision)
		if configuration.ContentRevision != 0 {
			fmt.Printf("\tcontent_revision=%d", configuration.ContentRevision)
		}
		fmt.Printf("\t%s\n", configuration.Name)
	}
	return 0
}

func readManagedModelCLI(path string, jsonOutput bool) (ManagedConfigurationModel, int) {
	limit := loadSettings().maxConfigBytes
	if limit <= 0 {
		limit = defaultMaxConfigBytes
	}
	data, err := readCandidate(path, limit)
	if err != nil {
		writeCLIError(os.Stderr, jsonOutput, "candidate_unreadable", err.Error())
		return ManagedConfigurationModel{}, 1
	}
	var model ManagedConfigurationModel
	if err := json.Unmarshal(data, &model); err != nil {
		writeCLIError(os.Stderr, jsonOutput, "invalid_arguments", "MODEL_FILE must contain a managed configuration JSON object")
		return ManagedConfigurationModel{}, 2
	}
	return model, 0
}

func writeAPIClientRequest(writer interface{ Write([]byte) (int, error) }, request apiRequest) error {
	data, err := json.Marshal(request)
	if err != nil {
		return err
	}
	_, err = writer.Write(append(data, '\n'))
	return err
}

type clientResponse struct {
	Type   string          `json:"type"`
	ID     string          `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *apiError       `json:"error"`
}

func readAPIClientResponse(reader *bufio.Reader, id string) (clientResponse, error) {
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return clientResponse{}, err
	}
	var response clientResponse
	if err := json.Unmarshal(line, &response); err != nil {
		return clientResponse{}, err
	}
	if response.Type != "response" || response.ID != id || (response.Error == nil && !isJSONObject(response.Result)) || (response.Error != nil && (len(response.Result) != 0 || response.Error.Code == "")) {
		return clientResponse{}, fmt.Errorf("invalid manager API response")
	}
	return response, nil
}

func outcomeExit(succeeded bool) int {
	if succeeded {
		return 0
	}
	return 1
}

func clientFailed(jsonOutput bool, failure *apiError, err error) bool {
	if err != nil {
		code := "manager_unavailable"
		if errors.Is(err, os.ErrDeadlineExceeded) {
			code = "deadline_exceeded"
		}
		failure = &apiError{Code: code, Message: err.Error()}
	}
	if failure == nil {
		return false
	}
	if jsonOutput {
		_ = json.NewEncoder(os.Stderr).Encode(map[string]*apiError{"error": failure})
	} else {
		writeCLIError(os.Stderr, false, failure.Code, failure.Message)
	}
	return true
}

func readCandidate(path string, limit int64) ([]byte, error) {
	if path != "-" {
		return readFileLimited(path, limit)
	}
	return readCandidateStream(os.Stdin, limit)
}
func readCandidateStream(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("configuration exceeds %d-byte limit", limit)
	}
	return data, err
}
