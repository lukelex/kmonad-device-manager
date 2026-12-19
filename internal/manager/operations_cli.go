package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

func init() {
	commandHelp = append(commandHelp,
		describe("operation list", "operation list", "List retained operations in update order.", "Returns operations.", "operation list"),
		describe("operation get", "operation get OPERATION_ID", "Inspect a retained operation.", "Returns operation with state and reason.", "operation get op_123", "OPERATION_ID", "ID from a start response or operation list."),
		describe("operation cancel", "operation cancel OPERATION_ID", "Cancel an active identification or input probe. Durable mutations cannot be cancelled.", "Returns the cancelled operation.", "operation cancel op_123", "OPERATION_ID", "ID of an active observation."))
}
func operationCLI(ctx context.Context, args []string, jsonOutput bool) int {
	if len(args) > 0 && args[0] == "wait" {
		return waitCLI(ctx, args, jsonOutput)
	}
	if len(args) == 1 && args[0] == "list" {
		data, failure, err := requestManagerAPI("operation.list", struct{}{})
		if clientFailed(jsonOutput, failure, err) {
			return 1
		}
		if jsonOutput {
			return printJSON(data)
		}
		var result struct {
			Operations []Operation `json:"operations"`
		}
		if err := json.Unmarshal(data, &result); err != nil {
			return invalidResponse(jsonOutput, err)
		}
		for _, op := range result.Operations {
			fmt.Printf("%s\t%s\t%s\t%s\n", op.ID, op.Kind, op.State, op.ReasonCode)
		}
		return 0
	}
	if len(args) != 2 || (args[0] != "get" && args[0] != "cancel") {
		return usageFailure(jsonOutput, "operation requires list, get OPERATION_ID or cancel OPERATION_ID")
	}
	op, failure, err := requestOperation("operation."+args[0], identifyCancelParams{OperationID: args[1]})
	if clientFailed(jsonOutput, failure, err) {
		return 1
	}
	return writeOperationCLI(op, jsonOutput)
}
func printJSON(value any) int {
	if err := json.NewEncoder(os.Stdout).Encode(value); err != nil {
		writeCLIError(os.Stderr, true, "output_failed", err.Error())
		return 1
	}
	return 0
}
func invalidResponse(jsonOutput bool, err error) int {
	writeCLIError(os.Stderr, jsonOutput, "invalid_response", err.Error())
	return 1
}

func init() {
	commandHelp = append(commandHelp, describe("operation wait", "operation wait OPERATION_ID [--timeout SECONDS]", "Wait for a terminal result without cancelling on timeout. Failed, rejected, cancelled, rolled back or timed out waits exit 1.", "Returns the terminal operation on stdout.", "operation wait op_123 --timeout 15", "OPERATION_ID", "Retained operation ID.", "--timeout SECONDS", "Wait 1–3600 seconds (default 30)."))
	for i, c := range commandHelp {
		if c.Name != "device identify" && c.Name != "device probe" {
			continue
		}
		c.Invocation = strings.Replace(c.Invocation, " [--json]", " [--wait] [--json]", 1)
		c.Options = append(c.Options, cliOptionHelp{"--wait", "Wait up to 35 seconds for completion; unsuccessful completion exits 1. Put this option last before --json."})
		c.Examples = append(c.Examples, strings.TrimSuffix(c.Examples[0], " --json")+" --wait --json")
		commandHelp[i] = c
	}
}
func waitCLI(ctx context.Context, args []string, jsonOutput bool) int {
	seconds := 30
	if len(args) == 4 && args[2] == "--timeout" {
		seconds, _ = strconv.Atoi(args[3])
	} else if len(args) != 2 {
		return usageFailure(jsonOutput, "operation wait requires OPERATION_ID [--timeout SECONDS]")
	}
	if seconds < 1 || seconds > 3600 || args[1] == "" {
		return usageFailure(jsonOutput, "expected operation ID and timeout from 1 to 3600 seconds")
	}
	return awaitOperation(ctx, args[1], time.Duration(seconds)*time.Second, jsonOutput)
}
func awaitOperation(parent context.Context, id string, timeout time.Duration, jsonOutput bool) int {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	for ctx.Err() == nil {
		var op Operation
		consumer := streamConsumer{snapshot: func(s Snapshot) (bool, error) {
			for _, item := range s.Operations {
				if item.ID == id {
					op = item
					switch item.State {
					case OperationWaiting, OperationQueued, OperationRunning, OperationCancelling:
						return false, nil
					}
					break
				}
			}
			return true, nil
		}, event: func(e Event) (bool, error) { return e.Type == EventOperationChanged, nil }}
		if failure := followState(ctx, consumer); failure != nil {
			clientFailed(jsonOutput, failure, nil)
			return 1
		}
		if ctx.Err() != nil {
			break
		}
		if op.ID == "" {
			writeCLIError(os.Stderr, jsonOutput, "not_found", "operation is not retained")
			return 1
		}
		switch op.State {
		case OperationWaiting, OperationQueued, OperationRunning, OperationCancelling:
			continue
		}
		if code := writeOperationCLI(op, jsonOutput); code != 0 {
			return code
		}
		return outcomeExit(op.State == OperationSucceeded)
	}
	code := "deadline_exceeded"
	if parent.Err() != nil {
		code = "cancelled"
	}
	writeCLIError(os.Stderr, jsonOutput, code, "stopped waiting for "+id)
	return 1
}
