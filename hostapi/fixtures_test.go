package hostapi_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/edynasty/LumenCortex/hostapi"
)

// addFixtures writes the wire fixture of a contract type that has none. It never rewrites an existing
// fixture: fixtures are the wire a released v1 client or server already speaks, so they are
// append-only. A fixture that no longer decodes is a breaking change, not a fixture to regenerate.
var addFixtures = flag.Bool("add-fixtures", false, "write missing Host API 1.4 fixtures (never overwrites)")

const fixtureDir = "testdata/v1"
const fixtureV11Dir = "testdata/v1.1"
const fixtureV12Dir = "testdata/v1.2"
const fixtureV13Dir = "testdata/v1.3"
const fixtureV14Dir = "testdata/v1.4"

// Field-preservation wire samples (not business-state assertions).
var v15WireSamples = map[string]string{
	"ContextWindowRequest":                `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"}}`,
	"ContextWindowView":                   `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"capturedAt":"2030-01-01T00:00:00Z","observationId":"observationid_1","sampleStatus":"samplestatus_1","step":"1","answeredSeq":"1","answeredAt":"2030-01-01T00:00:00Z","projectionMode":"projectionmode_1","modelContextLimit":{"quality":"quality_1","tokens":1},"limitSource":"limitsource_1","outputReserve":{"quality":"quality_1","tokens":1},"effectiveMargin":{"quality":"quality_1","tokens":1},"usableLimit":{"quality":"quality_1","tokens":1},"used":{"quality":"quality_1","tokens":1},"segments":[{"kind":"kind_1","quality":"quality_1","tokens":1}],"occupancy":1,"droppedGroups":"droppedgroups_1","firstIncludedSeq":"1","windowStartSeq":"1","lastReset":{"sequence":"1","at":"2030-01-01T00:00:00Z"},"lastCompaction":{"sequence":"1","at":"2030-01-01T00:00:00Z"},"sampleRelation":"samplerelation_1"}`,
	"ContextGraphRequest":                 `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"includeExperience":true}`,
	"ContextGraphView":                    `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"capturedAt":"2030-01-01T00:00:00Z","observationId":"observationid_1","stateVersion":"stateversion_1","nodes":[{"id":"id_1","kind":"kind_1","source":{"kind":"kind_1","ref":"ref_1","revision":"sha256:0000000000000000000000000000000000000000000000000000000000000000"},"status":"status_1","validation":"validation_1","freshness":"freshness_1","labelCode":"labelcode_1"}],"links":[{"from":"from_1","to":"to_1","kind":"kind_1"}],"attention":[{"nodeId":"nodeid_1","reason":"reason_1","validation":"validation_1","freshness":"freshness_1"}],"experienceStatus":"experiencestatus_1","truncated":true,"partialReasons":["partialreasons_1"],"prunedThrough":"prunedthrough_1","alertCoverage":"alertcoverage_1"}`,
	"VerificationGetRequest":              `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"}}`,
	"VerificationView":                    `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"recordStatus":"recordstatus_1","updatedAt":"2030-01-01T00:00:00Z","freshness":"freshness_1","claims":{"required":1,"confirmed":1,"stale":1,"unsettled":1,"rejected":1,"complete":true},"verifiedNow":true}`,
	"RecoveryChildPlanRequest":            `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"cursor":"cursor_1"}`,
	"RecoveryChildPlanResult":             `{"entries":[{"childId":"childid_1","kind":"kind_1","status":"status_1","subject":{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000"},"reason":"reason_1","faultRecoveriesRemaining":1,"withdrawn":true}],"next":"next_1"}`,
	"RecoveryChildEffectsRequest":         `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","cursor":"cursor_1","limit":1}`,
	"RecoveryChildEffectsResult":          `{"effects":[{"executionId":"executionid_1","sourceRunId":"sourcerunid_1","tool":"tool_1","argsDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","hasPreState":true,"current":{"executionId":"executionid_1","latestInspectionId":"latestinspectionid_1","latestReviewId":"latestreviewid_1","latestDisposition":"latestdisposition_1","reviewSatisfied":true}}],"next":"next_1"}`,
	"RecoveryChildInspectionsRequest":     `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","cursor":"cursor_1","limit":1}`,
	"RecoveryChildInspectionsResult":      `{"records":[{"recordId":"recordid_1","kind":"kind_1","executionId":"executionid_1","sourceRunId":"sourcerunid_1","observation":"observation_1","decision":"decision_1","reason":"reason_1","inspectorVersion":1,"evidenceDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","createdAt":"createdat_1","inspectionId":"inspectionid_1","disposition":"acknowledge"}],"next":"next_1"}`,
	"RecoveryChildInspectionRequest":      `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","recordId":"recordid_1"}`,
	"RecoveryChildInspectionResult":       `{"record":{"recordId":"recordid_1","kind":"kind_1","executionId":"executionid_1","sourceRunId":"sourcerunid_1","observation":"observation_1","decision":"decision_1","reason":"reason_1","inspectorVersion":1,"evidenceDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","createdAt":"createdat_1","inspectionId":"inspectionid_1","disposition":"acknowledge"},"current":{"executionId":"executionid_1","latestInspectionId":"latestinspectionid_1","latestReviewId":"latestreviewid_1","latestDisposition":"latestdisposition_1","reviewSatisfied":true}}`,
	"RecoveryChildReadObservationRequest": `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","requestId":"requestid_1","toolCallId":"toolcallid_1"}`,
	"RecoveryChildReadObservationResult":  `{"requestId":"requestid_1","toolCallDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","observation":"observation_1","reason":"reason_1"}`,
	"RecoveryChildDecisionRequest":        `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","command":{"commandNamespace":"commandnamespace_1","commandId":"commandid_1"}}`,
	"RecoveryChildDecisionResult":         `{"state":"state_1","inspection":{"recordId":"recordid_1","kind":"kind_1","executionId":"executionid_1","sourceRunId":"sourcerunid_1","observation":"observation_1","decision":"decision_1","reason":"reason_1","inspectorVersion":1,"evidenceDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","createdAt":"createdat_1","inspectionId":"inspectionid_1","disposition":"acknowledge"},"grant":{"authorization":{"commandNamespace":"commandnamespace_1","commandId":"commandid_1"},"state":"state_1"},"recovery":{"action":"resume","resultSessionId":"resultsessionid_1","resultRunId":"resultrunid_1","resultEpoch":"1","faultDebit":true,"stage":"stage_1"}}`,
	"RecoveryChildInspectRequest":         `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","executionId":"executionid_1"}`,
	"RecoveryChildInspectResult":          `{"stored":true,"record":{"recordId":"recordid_1","kind":"kind_1","executionId":"executionid_1","sourceRunId":"sourcerunid_1","observation":"observation_1","decision":"decision_1","reason":"reason_1","inspectorVersion":1,"evidenceDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","createdAt":"createdat_1","inspectionId":"inspectionid_1","disposition":"acknowledge"},"observation":"observation_1","decision":"decision_1","reason":"reason_1"}`,
	"RecoveryChildReviewRequest":          `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","executionId":"executionid_1","inspectionId":"inspectionid_1","expectedEvidenceDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","expectedReviewId":"expectedreviewid_1","disposition":"acknowledge"}`,
	"RecoveryChildReviewResult":           `{"record":{"recordId":"recordid_1","kind":"kind_1","executionId":"executionid_1","sourceRunId":"sourcerunid_1","observation":"observation_1","decision":"decision_1","reason":"reason_1","inspectorVersion":1,"evidenceDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000","createdAt":"createdat_1","inspectionId":"inspectionid_1","disposition":"acknowledge"}}`,
	"RecoveryChildReconcileRequest":       `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000"}`,
	"RecoveryChildReconcileResult":        `{"sessionId":"sessionid_1","runId":"runid_1","runEpoch":"1","status":"status_1","decision":"decision_1","appendedToolRows":1,"unknownRequests":1,"unknownExecutions":1}`,
	"RecoveryChildAuthorizeRequest":       `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","action":"resume","confirmWorktreeDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000"}`,
	"RecoveryChildAuthorizeResult":        `{"authorization":{"commandNamespace":"commandnamespace_1","commandId":"commandid_1"},"decision":"decision_1","action":"resume"}`,
	"RecoveryChildRecoverRequest":         `{"scope":{"workspaceId":"ws_alpha","sessionId":"s1"},"parentId":"parentid_1","runId":"runid_1","runEpoch":"1","subjectRevision":"sha256:0000000000000000000000000000000000000000000000000000000000000000","action":"resume","authorization":{"commandNamespace":"commandnamespace_1","commandId":"commandid_1"},"confirmWorktreeDigest":"sha256:0000000000000000000000000000000000000000000000000000000000000000"}`,
	"RecoveryChildRecoverResult":          `{"result":{"action":"resume","resultSessionId":"resultsessionid_1","resultRunId":"resultrunid_1","resultEpoch":"1","faultDebit":true,"stage":"stage_1"}}`,
	"SessionMembershipConfirmRequest":     `{"scope":{"workspaceId":"ws_alpha"},"sessionIds":["s1"]}`,
	"SessionMembershipConfirmResponse":    `{"workspaceId":"ws_alpha","entries":[{"sessionId":"s1","status":"present","resourceRevision":"r1"}]}`,
}

func fixtureDirectory(name string) string {
	switch {
	case v14DTOs[name]:
		return fixtureV14Dir
	case v13DTOs[name]:
		return fixtureV13Dir
	case v12DTOs[name]:
		return fixtureV12Dir
	case v11DTOs[name]:
		return fixtureV11Dir
	default:
		return fixtureDir
	}
}

// HP-G02/HP-G05: every contract type has a committed v1 wire fixture with every field set. The current
// DTO must decode it strictly (no field renamed, removed or retyped) and encode it back to the same
// JSON (no field silently dropped or reshaped). A response fixture with an added unknown field must
// still decode, as a newer server's response does for an older client.
func TestV1WireFixturesStillDecode(t *testing.T) {
	names := make([]string, 0, len(dtos))
	for name := range dtos {
		names = append(names, name)
	}
	sort.Strings(names)
	requests := map[string]bool{}
	for _, m := range hostapi.Catalog() {
		requests[m.Request] = true
	}
	for _, name := range names {
		typ := dtos[name]
		dir := fixtureDirectory(name)
		path := filepath.Join(dir, name+".json")
		// Sub-WP1 has a bounded file whitelist. The new fixtures are
		// inline; legacy files remain the compatibility authority.
		var want []byte
		var err error
		if v15DTOs[name] {
			want = []byte(v15WireSamples[name])
		} else {
			want, err = os.ReadFile(path)
		}
		if os.IsNotExist(err) && *addFixtures && dir == fixtureV14Dir {
			v := reflect.New(typ)
			fill(v.Elem(), 0)
			raw, err := json.MarshalIndent(v.Interface(), "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v (add with -add-fixtures)", name, err)
		}
		v := reflect.New(typ)
		dec := json.NewDecoder(bytes.NewReader(want))
		dec.DisallowUnknownFields()
		if err := dec.Decode(v.Interface()); err != nil {
			t.Fatalf("%s: the v1 fixture no longer decodes strictly: %v", name, err)
		}
		got, err := json.Marshal(v.Interface())
		if err != nil {
			t.Fatal(err)
		}
		var a, b any
		if err := json.Unmarshal(want, &a); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(got, &b); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("%s: the v1 fixture does not round-trip:\nfixture %s\ncurrent %s", name, want, got)
		}
		if !requests[name] {
			obj, ok := a.(map[string]any)
			if !ok {
				t.Fatalf("%s: fixture is not an object", name)
			}
			obj["fieldFromANewerServer"] = map[string]any{"x": 1}
			newer, _ := json.Marshal(obj)
			if err := json.Unmarshal(newer, reflect.New(typ).Interface()); err != nil {
				t.Fatalf("%s: a response with an added field does not decode: %v", name, err)
			}
		}
	}
	for _, dir := range []string{fixtureDir, fixtureV11Dir, fixtureV12Dir, fixtureV13Dir, fixtureV14Dir} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			name := e.Name()[:len(e.Name())-len(filepath.Ext(e.Name()))]
			if _, ok := dtos[name]; !ok || fixtureDirectory(name) != dir {
				t.Fatalf("unexpected fixture %s/%s", dir, e.Name())
			}
		}
	}
}

// fill sets every field of v to a deterministic non-zero value, one element per slice and map, so a
// fixture exercises every field the type has.
func fill(v reflect.Value, depth int) {
	if depth > 8 {
		return
	}
	switch v.Type() {
	case timeType:
		v.Set(reflect.ValueOf(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)))
		return
	case rawType:
		v.Set(reflect.ValueOf(json.RawMessage(`{"k":1}`)))
		return
	}
	switch v.Kind() {
	case reflect.String:
		if values, ok := openEnums[v.Type()]; ok && len(values) > 0 {
			v.SetString(values[0])
			return
		}
		v.SetString(fmt.Sprintf("%s-%d", v.Type().Name(), depth))
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(int64(depth + 1))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(depth + 1))
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1.5)
	case reflect.Pointer:
		p := reflect.New(v.Type().Elem())
		fill(p.Elem(), depth+1)
		v.Set(p)
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		fill(s.Index(0), depth+1)
		v.Set(s)
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		k, e := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fill(k, depth+1)
		fill(e, depth+1)
		m.SetMapIndex(k, e)
		v.Set(m)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			fill(v.Field(i), depth+1)
		}
	}
}
