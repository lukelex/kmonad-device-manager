package manager

import (
	"os"
	"testing"
)

func TestHistorySurvivesRestartAndRejectsChangedModel(t *testing.T) {
	root := t.TempDir()
	m := &manager{}
	if err := m.openManagedConfigurationStore(root); err != nil {
		t.Fatal(err)
	}
	old := managedConfiguration{Version: managedConfigurationStoreVersion, ID: "cfg_0123456789abcdef0123456789abcdef", Name: "Keyboard", Model: ManagedConfigurationModel{DeviceID: "dev_1", Behavior: "(defsrc a)"}, Revision: 3, ContentRevision: 1, ActiveRevision: 1, Digest: configurationDigest([]byte("first"))}
	if err := m.storeManagedConfiguration(old, []byte("first")); err != nil {
		t.Fatal(err)
	}
	next := old
	next.Revision = 4
	next.ContentRevision = 4
	next.Model.Behavior = "(defsrc b)"
	next.Digest = configurationDigest([]byte("second"))
	if err := m.archiveModel(old, &next); err != nil {
		t.Fatal(err)
	}
	if err := m.storeManagedConfiguration(next, []byte("second")); err != nil {
		t.Fatal(err)
	}
	reopened := &manager{}
	if err := reopened.openManagedConfigurationStore(root); err != nil {
		t.Fatal(err)
	}
	current := reopened.managedConfigs[old.ID]
	if model, failure := reopened.archivedModel(current, 1); failure != nil || model != old.Model {
		t.Fatalf("model after restart: %+v %v", model, failure)
	}
	if _, failure := reopened.archivedModel(current, 3); failure == nil || failure.Code != "not_found" {
		t.Fatal("accepted lifecycle-only revision")
	}
	if err := os.WriteFile(m.managedConfigurationPath(old)+".model", []byte(`{"device_id":"dev_2","behavior":"(defsrc a)"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, failure := reopened.archivedModel(current, 1); failure == nil || failure.Code != "configuration_changed" {
		t.Fatal("accepted altered model")
	}
}
