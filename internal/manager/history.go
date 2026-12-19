package manager

import (
	"encoding/json"
	"fmt"
)

// Only references committed alongside the current metadata are visible. An
// abandoned write or automatic rollback cannot promote a failed candidate.
const retainedModels = 32

type revisionRecord struct {
	Revision  uint64 `json:"revision"`
	Activated bool   `json:"activated"`
	Digest    string `json:"model_digest"`
}
type revisionHistory struct {
	Revision  uint64           `json:"revision"`
	Revisions []revisionRecord `json:"revisions"`
}

func revisionOf(c managedConfiguration) (revisionRecord, []byte) {
	data, _ := json.Marshal(c.Model)
	return revisionRecord{c.ContentRevision, c.ActiveRevision == c.ContentRevision, configurationDigest(data)}, data
}
func (m *manager) archiveModel(previous managedConfiguration, next *managedConfiguration) error {
	record, data := revisionOf(previous)
	if err := writeAtomicPrivateFile(m.managedConfigurationPath(previous)+".model", data, 0600); err != nil {
		return err
	}
	next.History = append([]revisionRecord{record}, previous.History[:min(len(previous.History), retainedModels-1)]...)
	return nil
}
func init() {
	commandHelp = append(commandHelp, describe("config history", "config history CONFIGURATION_ID", "Inspect the current model and up to 32 previous committed models, newest first. Activated indicates health confirmation. Lifecycle-only changes do not create models.", "Returns the current desired revision and revisions with revision, activated and model_digest.", "config history cfg_123", "CONFIGURATION_ID", "Managed ID from config list."))
}
func historyCLI(args []string, jsonOutput bool) int {
	if len(args) != 2 {
		return usageFailure(jsonOutput, "config history requires CONFIGURATION_ID")
	}
	data, failure, err := requestManagerAPI("configuration.history", map[string]string{"configuration_id": args[1]})
	if clientFailed(jsonOutput, failure, err) {
		return 1
	}
	if jsonOutput {
		return printJSON(data)
	}
	var history revisionHistory
	if err := json.Unmarshal(data, &history); err != nil {
		return invalidResponse(false, err)
	}
	fmt.Printf("DESIRED REVISION: %d\n", history.Revision)
	for _, r := range history.Revisions {
		fmt.Printf("%d\tactivated=%t\t%s\n", r.Revision, r.Activated, r.Digest)
	}
	return 0
}
