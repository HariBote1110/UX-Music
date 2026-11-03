package main

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestP1IntegrationContract(t *testing.T) {
	d := document(t)
	for name, fields := range map[string][]string{
		"EventEnvelope":      {"resourceId"},
		"EventSubscription":  {"lanes"},
		"JobDefinition":      {"jobId", "operationId", "ownerKind", "ownerDeviceId", "scopes", "input", "progressRevision", "progress", "itemPages"},
		"CredentialRecord":   {"secretRef", "needsPairing", "legacyPeerAddress"},
		"LegacyDeviceRecord": {"deviceId", "legacyAddress", "needsPairing"},
		"ReplicaProvenance":  {"unverifiedArtworkName", "originCountRaw", "quarantined", "originalValue"},
		"MigrationCommit":    {"appliedRevision", "backupRef", "summary"},
		"MigrationIdMapping": {"migrationId", "legacyKey", "newId", "kind"},
	} {
		t.Run(name, func(t *testing.T) {
			r := d.Components.Schemas[name]
			if r == nil {
				t.Fatalf("missing schema %s", name)
			}
			for _, field := range fields {
				if r.Value.Properties[field] == nil {
					t.Errorf("missing property %s.%s", name, field)
				}
			}
		})
	}
	if r := d.Components.Schemas["EventEnvelope"].Value.Properties["resourceId"]; r != nil && !r.Value.Type.Is("string") {
		t.Error("resourceId must be an opaque string")
	}
	if !slices.Contains(d.Components.Schemas["EventEnvelope"].Value.Required, "resourceId") {
		t.Error("resourceId must be required")
	}
	if r := d.Components.Schemas["EventSubscription"].Value.Properties["lanes"]; r != nil {
		if !r.Value.Type.Is("array") || r.Value.Items == nil || r.Value.Items.Ref != "#/components/schemas/EventLane" {
			t.Error("lanes must be an array of EventLane")
		}
	}
	for _, pair := range [][2]string{{"EventSubscription", "lanes"}, {"SelectionStatistic", "lastSkippedAt"}, {"TrackMetadata", "releaseDate"}} {
		for _, field := range d.Components.Schemas[pair[0]].Value.Required {
			if field == pair[1] {
				t.Errorf("%s.%s must be optional", pair[0], pair[1])
			}
		}
	}
	if d.Components.Schemas["TrackMetadata"].Value.Properties["releaseDate"].Value.Nullable {
		t.Error("releaseDate must not be nullable")
	}
	for _, name := range []string{"legacyAddress", "needsPairing"} {
		if d.Components.Schemas["Device"].Value.Properties[name] != nil {
			t.Errorf("private migration field on Device: %s", name)
		}
	}
}

func TestP1StorageValues(t *testing.T) {
	d := document(t)
	for _, pair := range [][2]string{{"JobDefinition", "input"}, {"ReplicaProvenance", "originalValue"}} {
		t.Run(pair[0]+"."+pair[1], func(t *testing.T) {
			r := d.Components.Schemas[pair[0]]
			if r == nil || r.Value.Properties[pair[1]] == nil {
				t.Fatal("missing JSON value property")
			}
			for _, value := range []any{nil, false, 1.25, "raw", []any{nil, true}, map[string]any{"raw": nil}} {
				if err := r.Value.Properties[pair[1]].Value.VisitJSON(value); err != nil {
					t.Errorf("JSON value %v rejected: %v", value, err)
				}
			}
		})
	}
	for name, value := range map[string]map[string]any{
		"JobDefinition":      {"jobId": "job_fixture", "operationId": "scanLibrary", "ownerKind": "local", "scopes": []any{}, "progressRevision": "0", "itemPages": float64(0)},
		"LegacyDeviceRecord": {"deviceId": "dev_fixture", "needsPairing": false},
		"MigrationIdMapping": {"migrationId": "migration_fixture", "legacyKey": "old", "newId": "new", "kind": "track"},
		"SelectionStatistic": {"score": 0.125, "algorithmVersion": "legacy"},
	} {
		t.Run(name, func(t *testing.T) {
			r := d.Components.Schemas[name]
			if r == nil {
				t.Fatal("missing schema", name)
			}
			if err := r.Value.VisitJSON(value); err != nil {
				t.Fatal(err)
			}
			for _, field := range r.Value.Required {
				original := value[field]
				delete(value, field)
				if err := r.Value.VisitJSON(value); err == nil {
					t.Errorf("missing required field %s accepted", field)
				}
				value[field] = original
			}
			if name == "JobDefinition" {
				value["itemPages"] = float64(-1)
				if err := r.Value.VisitJSON(value); err == nil {
					t.Error("negative itemPages accepted")
				}
			}
		})
	}
	summary := d.Components.Schemas["MigrationCommit"].Value.Properties["summary"]
	if summary == nil {
		t.Fatal("missing migration summary")
	}
	value := map[string]any{"entityCounts": map[string]any{"tracks": float64(3)}, "historyAppends": float64(1), "issues": float64(0)}
	if err := summary.Value.VisitJSON(value); err != nil {
		t.Fatal(err)
	}
	value["entityCounts"] = map[string]any{"tracks": float64(-1)}
	if err := summary.Value.VisitJSON(value); err == nil {
		t.Error("negative entity count accepted")
	}
}

func TestP1InternalExposure(t *testing.T) {
	d := document(t)
	for _, field := range []string{"kind", "cursor", "direction"} {
		if d.Components.Schemas["SyncCheckpointRecord"].Value.Properties[field] == nil {
			t.Errorf("internal checkpoint missing %s", field)
		}
	}
	for _, name := range append([]string{"TombstoneRecord", "JobDefinition", "LegacyDeviceRecord", "MigrationIdMapping", "TlsIdentityRecord", "PairingSecretRecord", "PeerAuthorisationRecord", "SyncPolicyRecord", "SyncCheckpointRecord", "SyncAckRecord", "CacheEntryRecord", "UploadRecord", "SidecarAssignmentRecord"}, phase2StorageSchemas...) {
		r := d.Components.Schemas[name]
		if r == nil || r.Value.Extensions["x-internal"] != true {
			t.Errorf("%s must exist and be x-internal", name)
		}
	}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(b, &obj); err != nil {
		t.Fatal(err)
	}
	for id, op := range operations(d) {
		t.Run(id, func(t *testing.T) {
			seen := map[string]bool{}
			var visit func(any)
			visit = func(v any) {
				switch v := v.(type) {
				case map[string]any:
					if v["x-internal"] == true {
						t.Error("operation reaches an internal schema")
					}
					if ref, ok := v["$ref"].(string); ok && strings.HasPrefix(ref, "#/") && !seen[ref] {
						seen[ref] = true
						visit(jsonPointer(t, obj, ref))
					}
					for _, child := range v {
						visit(child)
					}
				case []any:
					for _, child := range v {
						visit(child)
					}
				}
			}
			b, err := json.Marshal(op)
			if err != nil {
				t.Fatal(err)
			}
			var value any
			if err := json.Unmarshal(b, &value); err != nil {
				t.Fatal(err)
			}
			visit(value)
			for _, key := range []string{"x-request-schema", "x-response-schema"} {
				visit(jsonPointer(t, obj, "#/components/schemas/"+ext[string](t, op, key)))
			}
		})
	}
}

func TestAllNumbersUseFloat64(t *testing.T) {
	d := document(t)
	b, err := json.Marshal(d.Components.Schemas)
	if err != nil {
		t.Fatal(err)
	}
	var schemas any
	if err := json.Unmarshal(b, &schemas); err != nil {
		t.Fatal(err)
	}
	var visit func(any, string)
	visit = func(v any, path string) {
		switch v := v.(type) {
		case map[string]any:
			if v["type"] == "number" && v["format"] != "double" {
				t.Errorf("%s must use format double", path)
			}
			for key, child := range v {
				visit(child, path+"/"+key)
			}
		case []any:
			for _, child := range v {
				visit(child, path)
			}
		}
	}
	visit(schemas, "schemas")
	f, err := parser.ParseFile(token.NewFileSet(), "types.gen.go", read(t, "api/generated/go/types.gen.go"), 0)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	ast.Inspect(f, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			if id.Name == "float32" {
				t.Error("generated Go must use float64 for every number, including array items")
			}
			if id.Name == "float64" {
				count++
			}
		}
		return true
	})
	if count == 0 {
		t.Error("generated Go has no float64 numbers")
	}
}

var phase2StorageSchemas = []string{
	"PlaybackQueueRecord", "PlaybackRuntimeRecord", "EngineAttachmentRecord",
	"OfflineManifestPageRecord", "OfflineTransitionPageRecord", "ReconcileRecord",
	"ObservationReceiptRecord", "OfflinePlanRecord",
}

func TestStorageCollectionSchemas(t *testing.T) {
	d := document(t)
	if !slices.Contains(d.Components.Schemas["SyncCheckpointRecord"].Value.Required, "kind") {
		t.Error("stored checkpoints must identify their kind")
	}
	f, err := parser.ParseFile(token.NewFileSet(), "layout.go", read(t, "internal/storage/layout.go"), 0)
	if err != nil {
		t.Fatal(err)
	}
	constants := map[string]string{}
	mappings := map[string]string{}
	for _, decl := range f.Decls {
		g, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range g.Specs {
			v, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			if g.Tok == token.CONST {
				for i, name := range v.Names {
					literal, ok := v.Values[i].(*ast.BasicLit)
					if !ok {
						t.Fatalf("non-literal storage constant %s", name.Name)
					}
					constants[name.Name], err = strconv.Unquote(literal.Value)
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			if len(v.Names) != 1 || v.Names[0].Name != "Schemas" {
				continue
			}
			for _, element := range v.Values[0].(*ast.CompositeLit).Elts {
				pair := element.(*ast.KeyValueExpr)
				name := pair.Key.(*ast.Ident).Name
				schema, err := strconv.Unquote(pair.Value.(*ast.BasicLit).Value)
				if err != nil {
					t.Fatal(err)
				}
				if d.Components.Schemas[schema] == nil {
					t.Errorf("%s maps to missing schema %s", name, schema)
				}
				mappings[name] = schema
			}
		}
	}
	for name := range constants {
		// Legacy is the raw JSON adapter; SingletonID is an entity key.
		if name != "Legacy" && name != "SingletonID" && mappings[name] == "" {
			t.Errorf("missing schema mapping for %s", name)
		}
	}
	for constant, want := range map[string][2]string{
		"Tombstones":             {"tombstones", "TombstoneRecord"},
		"TlsIdentity":            {"tlsIdentity", "TlsIdentityRecord"},
		"PairingSecrets":         {"pairingSecrets", "PairingSecretRecord"},
		"PeerAuthorisations":     {"peerAuthorisations", "PeerAuthorisationRecord"},
		"SyncPolicy":             {"syncPolicy", "SyncPolicyRecord"},
		"SyncCheckpoints":        {"syncCheckpoints", "SyncCheckpointRecord"},
		"SyncAcks":               {"syncAcks", "SyncAckRecord"},
		"CacheEntries":           {"cacheEntries", "CacheEntryRecord"},
		"Uploads":                {"uploads", "UploadRecord"},
		"SidecarAssignment":      {"sidecarAssignment", "SidecarAssignmentRecord"},
		"PlaybackQueues":         {"playbackQueues", "PlaybackQueueRecord"},
		"PlaybackRuntime":        {"playbackRuntime", "PlaybackRuntimeRecord"},
		"EngineAttachments":      {"engineAttachments", "EngineAttachmentRecord"},
		"OfflineManifestPages":   {"offlineManifestPages", "OfflineManifestPageRecord"},
		"OfflineTransitionPages": {"offlineTransitionPages", "OfflineTransitionPageRecord"},
		"OfflineReconciles":      {"offlineReconciles", "ReconcileRecord"},
		"ObservationReceipts":    {"observationReceipts", "ObservationReceiptRecord"},
		"OfflinePlanRecords":     {"offlinePlanRecords", "OfflinePlanRecord"},
	} {
		if constants[constant] != want[0] || mappings[constant] != want[1] {
			t.Errorf("%s must map %s to %s", constant, want[0], want[1])
		}
	}
}

func TestPhase2StorageContract(t *testing.T) {
	d := document(t)
	for _, name := range phase2StorageSchemas {
		r := d.Components.Schemas[name]
		if r == nil || r.Value.Extensions["x-internal"] != true {
			t.Errorf("%s must exist and be x-internal", name)
		}
	}
	for _, pair := range [][4]string{
		{"EngineAttachmentRecord", "state", "EngineAttachment", "state"},
		{"ReconcileRecord", "phase", "ReconcileResult", "phase"},
		{"ReconcileRecord", "positionDisposition", "ReconcileResult", "positionDisposition"},
	} {
		r := d.Components.Schemas[pair[0]]
		if r == nil {
			continue
		}
		p := r.Value.Properties[pair[1]]
		if p == nil || !slices.Equal(p.Value.Enum, d.Components.Schemas[pair[2]].Value.Properties[pair[3]].Value.Enum) {
			t.Errorf("enum mismatch: %s.%s", pair[0], pair[1])
		}
	}
	// OfflinePlanRecord carries the full C02 lifecycle, unlike the public OfflinePlanState.
	if r := d.Components.Schemas["OfflinePlanRecord"]; r != nil {
		want := []any{"preparing", "ready", "transferring", "verified", "active", "retiring", "retired", "expired"}
		if p := r.Value.Properties["state"]; p == nil || !slices.Equal(p.Value.Enum, want) {
			t.Errorf("OfflinePlanRecord.state must list the full C02 lifecycle")
		}
	}
	for _, name := range []string{"OfflineManifestPageRecord", "OfflineTransitionPageRecord"} {
		r := d.Components.Schemas[name]
		if r == nil {
			continue
		}
		items := r.Value.Properties["items"]
		if items == nil || items.Value.MaxItems == nil || *items.Value.MaxItems != 200 {
			t.Errorf("%s must limit pages to 200 items", name)
		}
	}
	if r := d.Components.Schemas["PlaybackQueueRecord"]; r != nil {
		for _, field := range []string{"entries", "playOrder"} {
			p := r.Value.Properties[field]
			if p == nil || (p.Value.MaxItems != nil && *p.Value.MaxItems < 100000) {
				t.Errorf("%s must hold 100000 entries", field)
			}
		}
	}
}

func TestPublicEngineAttachmentEnumNames(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "types.gen.go", read(t, "api/generated/go/types.gen.go"), 0)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"AttachedIdle": false, "Claimed": false, "Detached": false, "Releasing": false}
	ast.Inspect(f, func(n ast.Node) bool {
		v, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		typ, ok := v.Type.(*ast.Ident)
		if !ok || typ.Name != "EngineAttachmentState" {
			return true
		}
		for _, name := range v.Names {
			if _, ok := want[name.Name]; ok {
				want[name.Name] = true
			}
		}
		return true
	})
	for name, found := range want {
		if !found {
			t.Errorf("public EngineAttachmentState constant %s must be preserved", name)
		}
	}
}

func TestP3C2Contract(t *testing.T) {
	d := document(t)
	for name, value := range map[string]map[string]any{
		"LibraryItemResult":       {"kind": "libraryItemResult", "trackId": "track_test", "action": "locatorRemoved"},
		"ArtworkImportItemResult": {"kind": "artworkImportItemResult", "artworkId": "art_test", "assetId": "asset_test", "sha256": strings.Repeat("a", 64), "byteSize": "12", "mediaType": "image/png"},
		"DiscTrackItemResult":     {"kind": "discTrackItemResult", "trackNumber": float64(1)},
		"MtpPlanItemResult":       {"kind": "mtpPlanItemResult", "entryId": "entry_test", "unmatchedReason": "noLibraryMatch"},
		"MtpEntryItemResult":      {"kind": "mtpEntryItemResult", "entryId": "entry_test"},
		"DiscoveryItemResult":     {"kind": "discoveryItemResult", "candidate": map[string]any{"deviceId": "dev_test", "displayName": "Test", "roles": []any{"host"}}},
		"PeerPairingItemResult":   {"kind": "peerPairingItemResult", "deviceId": "dev_test"},
	} {
		t.Run(name, func(t *testing.T) {
			ref := d.Components.Schemas[name]
			if ref == nil {
				t.Fatalf("missing schema %s", name)
			}
			if err := ref.Value.VisitJSON(value); err != nil {
				t.Fatal(err)
			}
			union := d.Components.Schemas["JobItemResult"].Value
			if union.Discriminator.Mapping[value["kind"].(string)].Ref != "#/components/schemas/"+name {
				t.Error("missing discriminator mapping")
			}
			if err := union.VisitJSON(value); err != nil {
				t.Fatal(err)
			}
		})
	}
	for name, fields := range map[string][]string{"TrackMetadataItem": {"fileTitle", "fileAlbumTitle"}, "MetadataUpdateItemResult": {"libraryOnlyReason"}} {
		for _, field := range fields {
			schema := d.Components.Schemas[name].Value
			if schema.Properties[field] == nil {
				t.Errorf("missing %s.%s", name, field)
			}
			if slices.Contains(schema.Required, field) {
				t.Errorf("%s.%s must be optional", name, field)
			}
		}
	}
	reason := d.Components.Schemas["MetadataLibraryOnlyReason"]
	if reason == nil {
		t.Error("missing shared metadata reason")
	} else {
		for _, value := range []string{"no readable local file", "file tags could not be read", "file tags are not writable", "audio format or file permissions do not permit tag writeback", "unsupported format", "tag writeback was not requested", "writeTagsDisabled"} {
			if err := reason.Value.VisitJSON(value); err != nil {
				t.Error(err)
			}
		}
		if err := reason.Value.VisitJSON("arbitrary reason"); err == nil {
			t.Error("untyped reason accepted")
		}
	}
	for _, pair := range [][2]string{{"TrackMetadataItem", "unwritableReason"}, {"MetadataUpdateItemResult", "libraryOnlyReason"}} {
		field := d.Components.Schemas[pair[0]].Value.Properties[pair[1]]
		if field == nil || field.Ref != "#/components/schemas/MetadataLibraryOnlyReason" {
			t.Errorf("%s.%s must use shared enum", pair[0], pair[1])
		}
	}
	if slices.Contains(d.Components.Schemas["ArtworkAssignmentResult"].Value.Required, "artworkId") {
		t.Error("clear result must omit artworkId")
	}
	if !slices.Contains(d.Components.Schemas["ArtworkAssignment"].Value.Required, "artworkId") {
		t.Error("assignment must specify set or clear")
	}
	if ref := d.Components.Schemas["DiscTrackItemResult"]; ref != nil {
		if err := ref.Value.VisitJSON(map[string]any{"kind": "discTrackItemResult", "trackNumber": float64(0)}); err == nil {
			t.Error("track zero accepted")
		}
	}
	if ref := d.Components.Schemas["TombstoneRecord"]; ref != nil {
		for _, field := range []string{"collection", "entityId", "deletedAt", "revision"} {
			if !slices.Contains(ref.Value.Required, field) {
				t.Errorf("tombstone requires %s", field)
			}
		}
		if ref.Value.Properties["revision"].Ref != "#/components/schemas/Revision" || ref.Value.Properties["deletedAt"].Value.Format != "date-time" {
			t.Error("tombstone types")
		}
	}
}
