package manager

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const managedConfigurationStoreVersion = 1

type managedConfiguration struct {
	Version   int                       `json:"version"`
	Ownership ConfigurationOwnership    `json:"ownership"`
	ID        string                    `json:"id"`
	Name      string                    `json:"name"`
	Model     ManagedConfigurationModel `json:"model"`
	Revision  uint64                    `json:"revision"`
	// ContentRevision names the immutable rendered KMonad revision. Desired
	// lifecycle changes increment Revision without rewriting candidate bytes.
	ContentRevision uint64 `json:"content_revision"`
	// ActiveRevision is the last content revision whose process passed the
	// manager health check. It is intentionally independent from lifecycle-only
	// desired revisions and from a candidate awaiting activation.
	ActiveRevision uint64 `json:"active_revision"`
	Digest         string `json:"digest"`
	Enabled        bool   `json:"enabled"`
}

func (m *manager) openManagedConfigurationStore(base string) error {
	if base == "" {
		return fmt.Errorf("manager state directory is empty")
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(base, 0o700); err != nil {
		return err
	}
	m.managedConfigDir = filepath.Join(base, "configurations")
	m.idempotencyPath = filepath.Join(base, "idempotency.json")
	if err := m.loadIdempotencyRecords(); err != nil {
		// The reconciliation service remains available, but no keyed mutation
		// may be accepted until the durable journal is readable.
		logf("idempotency journal unavailable: %v", err)
		m.idempotencyPath = ""
	}
	m.externalRegistryPath = filepath.Join(base, "external-configurations.json")
	if err := os.MkdirAll(m.managedConfigDir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(m.managedConfigDir, 0o700); err != nil {
		return err
	}
	if m.managedConfigs == nil {
		m.managedConfigs = make(map[string]managedConfiguration)
	}
	if m.managedTampered == nil {
		m.managedTampered = make(map[string]bool)
	}
	entries, err := os.ReadDir(m.managedConfigDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := readFileLimited(filepath.Join(m.managedConfigDir, entry.Name()), defaultMaxConfigBytes)
		if err != nil {
			continue
		}
		var configuration managedConfiguration
		if json.Unmarshal(data, &configuration) != nil {
			continue
		}
		configuration = normalizedManagedConfiguration(configuration)
		if !validManagedConfiguration(configuration) {
			continue
		}
		content, err := readFileLimited(m.managedConfigurationPath(configuration), defaultMaxConfigBytes)
		if err != nil || configurationDigest(content) != configuration.Digest {
			m.managedConfigs[configuration.ID] = configuration
			m.managedTampered[configuration.ID] = true
			continue
		}
		m.managedConfigs[configuration.ID] = configuration
	}
	return nil
}

func (m *manager) managedConfigurationPath(configuration managedConfiguration) string {
	configuration = normalizedManagedConfiguration(configuration)
	return filepath.Join(m.managedConfigDir, configuration.ID, fmt.Sprintf("%020d.kbd", configuration.ContentRevision))
}

func (m *manager) managedConfigurationMetadataPath(id string) string {
	return filepath.Join(m.managedConfigDir, id+".json")
}

func (m *manager) storeManagedConfiguration(configuration managedConfiguration, content []byte) error {
	configuration = normalizedManagedConfiguration(configuration)
	if !validManagedConfiguration(configuration) || m.managedConfigDir == "" {
		return fmt.Errorf("managed configuration storage is unavailable")
	}
	if configurationDigest(content) != configuration.Digest {
		return fmt.Errorf("managed configuration content does not match its digest")
	}
	directory := filepath.Dir(m.managedConfigurationPath(configuration))
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		return err
	}
	if err := writeAtomicPrivateFile(m.managedConfigurationPath(configuration), content, 0o400); err != nil {
		return err
	}
	if err := m.storeManagedConfigurationMetadata(configuration); err != nil {
		return err
	}
	if m.managedConfigs == nil {
		m.managedConfigs = make(map[string]managedConfiguration)
	}
	m.managedConfigs[configuration.ID] = configuration
	return nil
}

func (m *manager) storeManagedConfigurationMetadata(configuration managedConfiguration) error {
	configuration = normalizedManagedConfiguration(configuration)
	if !validManagedConfiguration(configuration) || m.managedConfigDir == "" {
		return fmt.Errorf("managed configuration storage is unavailable")
	}
	data, err := json.Marshal(configuration)
	if err != nil {
		return err
	}
	if err := writeAtomicPrivateFile(m.managedConfigurationMetadataPath(configuration.ID), append(data, '\n'), 0o600); err != nil {
		return err
	}
	if m.managedConfigs == nil {
		m.managedConfigs = make(map[string]managedConfiguration)
	}
	m.managedConfigs[configuration.ID] = configuration
	return nil
}

func (m *manager) removeManagedConfigurationMetadata(id string) error {
	if !validConfigurationID(id) || m.managedConfigDir == "" {
		return fmt.Errorf("managed configuration storage is unavailable")
	}
	if err := os.Remove(m.managedConfigurationMetadataPath(id)); err != nil && !os.IsNotExist(err) {
		return err
	}
	delete(m.managedConfigs, id)
	return syncDirectory(m.managedConfigDir)
}

func (m *manager) confirmManagedConfigurationActive(path string) error {
	for id, configuration := range m.managedConfigs {
		if m.managedConfigurationPath(configuration) != path || configuration.ActiveRevision == configuration.ContentRevision {
			continue
		}
		configuration.ActiveRevision = configuration.ContentRevision
		if err := m.storeManagedConfigurationMetadata(configuration); err != nil {
			return err
		}
		m.managedConfigs[id] = configuration
		return nil
	}
	return nil
}

func writeAtomicFile(path string, data []byte, mode os.FileMode) error {
	temporary := path + ".tmp"
	file, err := os.OpenFile(temporary, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	remove := true
	defer func() {
		_ = file.Close()
		if remove {
			_ = os.Remove(temporary)
		}
	}()
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Chmod(mode); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		return err
	}
	remove = false
	return syncDirectory(filepath.Dir(path))
}

// Compare the actual sidecar so missing, damaged or mispermissioned
// registries are repaired even when the in-memory inventory is unchanged.
func writeRegistry(path string, data []byte) error {
	if info, err := os.Lstat(path); err == nil && info.Mode() == 0o600 && info.Size() == int64(len(data)) {
		if current, err := readFileLimited(path, info.Size()); err == nil && bytes.Equal(current, data) {
			return nil
		}
	}
	return writeAtomicPrivateFile(path, data, 0o600)
}

func writeAtomicPrivateFile(path string, data []byte, mode os.FileMode) error {
	return writeAtomicFile(path, data, mode)
}

func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

func (m *manager) configurationPaths() ([]string, error) {
	return m.enumerateConfigurations(nil)
}

type parsedInput struct {
	device string
	err    error
}

type configurationInputs struct {
	paths   []string
	managed map[string]parsedInput
	limit   int64
}

func (m *manager) configurationInputs() (configurationInputs, error) {
	inputs := configurationInputs{limit: m.maxConfigBytes}
	if len(m.managedConfigs) > 0 {
		inputs.managed = make(map[string]parsedInput, len(m.managedConfigs))
	}
	paths, err := m.enumerateConfigurations(inputs.managed)
	inputs.paths = paths
	return inputs, err
}

func (inputs configurationInputs) read(path string, sources map[string]externalSource) parsedInput {
	if input, ok := inputs.managed[path]; ok {
		return input
	}
	data, err := readFileLimited(path, inputs.limit)
	if err != nil {
		return parsedInput{err: err}
	}
	device, err := deviceFileFromData(data)
	if sources != nil {
		sources[path] = externalSource{device: device, digest: sha256.Sum256(data)}
	}
	return parsedInput{device, err}
}

// Consumers that need a device can parse the bytes just checked for
// integrity. Never retain source bytes or use these results for launch.
func (m *manager) enumerateConfigurations(inputs map[string]parsedInput) ([]string, error) {
	paths := make([]string, 0, len(m.externalConfigs)+len(m.managedConfigs))
	if m.configDir != "" {
		entries, err := os.ReadDir(m.configDir)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		checkAdoption := m.hasAdoptions()
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".kbd") {
				path := filepath.Join(m.configDir, entry.Name())
				if !checkAdoption || !m.externalConfigurationIsAdopted(path) {
					paths = append(paths, path)
				}
			}
		}
	}
	for _, configuration := range m.managedConfigs {
		if !configuration.Enabled {
			continue
		}
		path := m.managedConfigurationPath(configuration)
		data, intact := m.readManagedRevision(configuration, path)
		if !intact {
			continue
		}
		paths = append(paths, path)
		if inputs != nil && m.maxConfigBytes > 0 {
			device, err := deviceFileFromData(data)
			inputs[path] = parsedInput{device, err}
		}
	}
	sort.Strings(paths)
	return paths, nil
}

func validManagedConfiguration(configuration managedConfiguration) bool {
	return configuration.Version == managedConfigurationStoreVersion && configuration.Ownership == ConfigurationManaged && validConfigurationID(configuration.ID) &&
		strings.TrimSpace(configuration.Name) != "" && configuration.Revision > 0 && configuration.ContentRevision > 0 && configuration.Digest != "" &&
		configuration.Model.DeviceID != "" && !containsManagerOwnedConfiguration(configuration.Model.Behavior)
}

func normalizedManagedConfiguration(configuration managedConfiguration) managedConfiguration {
	if configuration.Ownership == "" {
		configuration.Ownership = ConfigurationManaged
	}
	if configuration.ContentRevision == 0 {
		configuration.ContentRevision = configuration.Revision
	}
	return configuration
}

func validConfigurationID(id string) bool {
	if len(id) != 36 || !strings.HasPrefix(id, "cfg_") {
		return false
	}
	_, err := hex.DecodeString(id[4:])
	return err == nil
}

func newConfigurationID() (string, error) {
	data := make([]byte, 16)
	if _, err := rand.Read(data); err != nil {
		return "", err
	}
	return "cfg_" + hex.EncodeToString(data), nil
}

func configurationDigest(content []byte) string {
	encoded := encodedDigest(content)
	return string(encoded[:])
}

func encodedDigest(content []byte) [sha256.Size * 2]byte {
	digest := sha256.Sum256(content)
	var encoded [sha256.Size * 2]byte
	hex.Encode(encoded[:], digest[:])
	return encoded
}

func matchesDigest(content []byte, expected string) bool {
	encoded := encodedDigest(content)
	return string(encoded[:]) == expected
}
