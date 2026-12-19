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

type rollbackParams struct {
	ConfigurationID  string `json:"configuration_id"`
	ExpectedRevision uint64 `json:"expected_revision"`
	TargetRevision   uint64 `json:"target_revision"`
}

func (m *manager) archivedModel(c managedConfiguration, target uint64) (ManagedConfigurationModel, *apiError) {
	var model ManagedConfigurationModel
	for _, r := range c.History {
		if r.Revision != target {
			continue
		}
		c.ContentRevision = target
		data, err := readFileLimited(m.managedConfigurationPath(c)+".model", 2*defaultMaxConfigBytes)
		if err != nil || !matchesDigest(data, r.Digest) || json.Unmarshal(data, &model) != nil {
			return ManagedConfigurationModel{}, &apiError{Code: "configuration_changed", Message: "archived model missing or changed"}
		}
		return model, nil
	}
	return model, &apiError{Code: "not_found", Message: "target is not a retained prior revision"}
}
func init() {
	commandHelp = append(commandHelp, describe("config rollback", "config rollback CONFIGURATION_ID --to TARGET --revision REVISION [--idempotency-key KEY]", "Restore a prior managed model as a new revision, preserving name and enablement. Revalidate it and confirm activation when enabled. Rejection or automatic rollback exits 1.", "Returns operation with state, validation and configuration_revision.", "config rollback cfg_123 --to 1 --revision 4", "CONFIGURATION_ID", "Managed ID from config list.", "--to TARGET", "Positive prior model revision from history.", "--revision REVISION", "Current desired revision.", "--idempotency-key KEY", "Stable retry key of 1–128 bytes."))
}
