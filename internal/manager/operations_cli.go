package manager

import (
	"encoding/json"
	"fmt"
	"os"
)

func init() {
	commandHelp = append(commandHelp,
		describe("operation list", "operation list", "List retained operations in update order.", "Returns operations.", "operation list"),
		describe("operation get", "operation get OPERATION_ID", "Inspect a retained operation.", "Returns operation with state and reason.", "operation get op_123", "OPERATION_ID", "ID from a start response or operation list."),
		describe("operation cancel", "operation cancel OPERATION_ID", "Cancel an active identification or input probe. Durable mutations cannot be cancelled.", "Returns the cancelled operation.", "operation cancel op_123", "OPERATION_ID", "ID of an active observation."))
}
func operationCLI(args []string, jsonOutput bool) int {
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
