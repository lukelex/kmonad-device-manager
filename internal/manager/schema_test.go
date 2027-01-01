package manager

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

//go:generate go test -run ^TestWireSchema$ -count=1 . -args -update-schema

var updateSchema = flag.Bool("update-schema", false, "update the published wire schema")

type schema map[string]any

func object(props schema, required ...string) schema {
	s := schema{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}
func ref(name string) schema { return schema{"$ref": "#/$defs/" + name} }
func (defs schema) shape(t reflect.Type) schema {
	if t == reflect.TypeFor[time.Time]() {
		return schema{"type": "string", "format": "date-time"}
	}
	switch t.Kind() {
	case reflect.Pointer:
		return defs.shape(t.Elem())
	case reflect.String:
		return schema{"type": "string"}
	case reflect.Bool:
		return schema{"type": "boolean"}
	case reflect.Int, reflect.Int64, reflect.Uint64, reflect.Uint32, reflect.Uint16:
		return schema{"type": "integer"}
	case reflect.Map:
		if t == reflect.TypeFor[map[string]*runtimeStatus]() {
			return schema{"type": "object", "additionalProperties": defs.shape(t.Elem())}
		}
		return schema{"type": []string{"object", "null"}}
	case reflect.Slice:
		return schema{"type": []string{"array", "null"}, "items": defs.shape(t.Elem())}
	case reflect.Struct:
		name := t.Name()
		if _, ok := defs[name]; ok {
			return ref(name)
		}
		props := schema{}
		var required []string
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			key, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
			if !f.IsExported() || key == "-" {
				continue
			}
			if key == "" {
				key = f.Name
			}
			props[key] = defs.shape(f.Type)
			if !strings.Contains(opts, "omitempty") {
				required = append(required, key)
			}
		}
		defs[name] = object(props, required...)
		return ref(name)
	default:
		panic(t.String())
	}
}
func wireSchema(t *testing.T) schema {
	defs := schema{}
	shape := func(v any) schema { return defs.shape(reflect.TypeOf(v)) }
	text := schema{"type": "string", "minLength": 1}
	positive := schema{"type": "integer", "minimum": 1}
	number := schema{"type": "integer", "minimum": 0}
	single := func(k string, v schema) schema { return object(schema{k: v}, k) }
	op := single("operation", shape(Operation{}))
	config := single("configuration_id", text)
	empty := object(schema{})
	create := object(schema{"model": shape(ManagedConfigurationModel{}), "name": text}, "model", "name")
	update := object(schema{"model": shape(ManagedConfigurationModel{}), "name": text, "configuration_id": text, "expected_revision": positive}, "model", "configuration_id", "expected_revision")
	create["not"] = schema{"anyOf": []schema{{"required": []string{"configuration_id"}}, {"required": []string{"expected_revision"}}}}
	cursor := object(schema{"cursor": text, "after_event_id": number, "after_server_id": text})
	cursor["oneOf"] = []schema{{"maxProperties": 0}, {"required": []string{"cursor"}, "maxProperties": 1}, {"required": []string{"after_event_id", "after_server_id"}, "maxProperties": 2}}
	settingsInput := object(schema{"control": schema{"type": "boolean"}, "persist": schema{"type": "boolean"}, "statistics": schema{"type": "boolean"}, "apps": schema{"type": []string{"object", "null"}, "additionalProperties": text}, "mouse_layer": schema{"type": "string"}})
	settingsInput["additionalProperties"] = false
	fields := settingsInput["properties"].(schema)
	fields["mouse_timeout_ms"] = schema{"type": "integer", "minimum": 0, "maximum": 60000}
	fields["titles"] = schema{"type": "array", "items": object(schema{"app": text, "pattern": text, "alias": text}, "app", "pattern", "alias")}
	settingsRequest := object(schema{"action": schema{"enum": []string{"get", "set", "reset", "reset-state"}}, "configuration_id": text, "settings": settingsInput}, "action", "configuration_id")
	settingsRequest["additionalProperties"] = false
	settingsRequest["if"] = object(schema{"action": schema{"const": "set"}})
	settingsRequest["then"] = schema{"required": []string{"settings"}}
	settingsRequest["else"] = schema{"not": schema{"required": []string{"settings"}}}
	controlRequest := object(schema{"configuration_id": text, "action": schema{"enum": []string{"status", "layers", "base", "toggle-lock", "lock", "unlock", "term"}}, "value": text}, "configuration_id", "action")
	controlRequest["if"] = object(schema{"action": schema{"enum": []string{"status", "layers"}}})
	controlRequest["then"] = schema{"not": schema{"required": []string{"value"}}}
	controlRequest["else"] = schema{"required": []string{"value"}}
	methods := map[string]struct{ params, result schema }{
		"session.hello":    {single("supported_versions", schema{"type": "array", "contains": schema{"const": 1}}), object(schema{"selected_version": schema{"const": 1}, "server_id": text, "manager_version": text, "state_revision": number}, "selected_version", "server_id", "manager_version", "state_revision")},
		"runtime.settings": {settingsRequest, shape(settingsResult{})},
		"runtime.control":  {controlRequest, shape(runtimeStatus{})},
		"manager.get":      {empty, shape(ManagerInfo{})}, "snapshot.get": {empty, shape(Snapshot{})}, "events.subscribe": {cursor, shape(eventSubscriptionResult{})},
		"device.list": {empty, shape(deviceListResult{})}, "device.get": {single("device_id", text), single("device", shape(Device{}))},
		"device.identify.start": {shape(identifyStartParams{}), op}, "device.identify.cancel": {shape(identifyCancelParams{}), op},
		"device.inputscan.get": {shape(inputScanParams{}), single("inputscan", shape(InputScan{}))}, "device.inputscan.probe": {shape(probeStartParams{}), op}, "device.inputscan.cancel": {shape(identifyCancelParams{}), op},
		"operation.list": {empty, single("operations", shape([]Operation{}))}, "operation.get": {shape(identifyCancelParams{}), op}, "operation.cancel": {shape(identifyCancelParams{}), op},
		"configuration.list": {empty, shape(configurationListResult{})}, "configuration.get": {config, single("configuration", shape(Configuration{}))}, "configuration.model.get": {config, shape(modelResult{})}, "configuration.history": {config, shape(revisionHistory{})},
		"configuration.export": {shape(configurationExportParams{}), shape(configurationExportResult{})}, "configuration.content.get": {shape(configurationContentParams{}), shape(configurationContentResult{})},
		"configuration.create": {create, op}, "configuration.update": {update, op}, "configuration.apply": {schema{"oneOf": []schema{create, update}}, op}, "configuration.adopt": {shape(configurationAdoptParams{}), op}, "configuration.rollback": {shape(rollbackParams{}), op}, "configuration.delete": {shape(configurationDeleteParams{}), op}, "configuration.set_enabled": {shape(configurationSetEnabledParams{}), op},
		"validation.preview": {schema{"oneOf": []schema{single("model", shape(ManagedConfigurationModel{})), single("content", text)}}, single("validation", shape(ValidationResult{}))},
	}
	var requests, results []schema
	names := []string{"session.hello"}
	for name := range apiMethods {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		method, ok := methods[name]
		if !ok {
			t.Fatalf("missing schema for %s", name)
		}
		required := []string{"type", "id", "method", "params"}
		if isIdempotentMutationMethod(name) {
			required = append(required, "idempotency_key")
		}
		defs[name+".params"] = method.params
		defs[name+".result"] = method.result
		requests = append(requests, object(schema{"type": schema{"const": "request"}, "id": text, "method": schema{"const": name}, "params": ref(name + ".params"), "deadline_ms": schema{"type": "integer", "minimum": 1, "maximum": 30000}, "idempotency_key": schema{"type": "string", "minLength": 1, "maxLength": 128}}, required...))
		results = append(results, ref(name+".result"))
	}
	defs["request"] = schema{"oneOf": requests}
	response := object(schema{"type": schema{"const": "response"}, "id": schema{"type": "string"}, "result": schema{"anyOf": results}, "error": shape(apiError{})}, "type", "id")
	response["oneOf"] = []schema{{"required": []string{"result"}}, {"required": []string{"error"}}}
	defs["response"] = response
	defs["event"] = schema{"allOf": []schema{shape(Event{}), single("type", schema{"const": "event"})}}
	return schema{"$schema": "https://json-schema.org/draft/2020-12/schema", "title": "KMonad Device Manager v1 frame", "$defs": defs, "oneOf": []schema{ref("request"), ref("response"), ref("event")}}
}
func TestWireSchema(t *testing.T) {
	data, err := json.MarshalIndent(wireSchema(t), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	const path = "../../docs/manager-api-v1.schema.json"
	if *updateSchema {
		if err := os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	stored, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(stored, data) {
		t.Fatal("regenerate API schema with go generate ./internal/manager")
	}
}
