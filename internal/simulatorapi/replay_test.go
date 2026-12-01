package simulatorapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/xianyu11-x/matchSystem/internal/simulator"
	"github.com/xianyu11-x/matchSystem/pkg/matchsystem"
)

type replayFakeService struct {
	fakeService
	extractRequest simulator.ReplayExtractRequest
	replayRequest  simulator.ReplayRequest
	timeline       string
}

func TestReplayHTTPScheduledRunsRealNodeAndValidatesRange(t *testing.T) {
	ctx := context.Background()
	scenario := apiScenario()
	runtime, err := simulator.NewSimulator(scenario)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	if _, err := runtime.AddTicket(ctx, simulator.TicketInput{Rule: scenario.Rules[0].LogicalNode.Rule, TicketID: 42, CreatedAt: 1000}); err != nil {
		t.Fatal(err)
	}
	instances, err := runtime.ExtractTimeline(ctx, simulator.ReplayExtractRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var selected string
	for _, instance := range instances.Instances {
		if instance.EventCount == 2 {
			selected = instance.InstanceID
		}
	}
	if selected == "" {
		t.Fatalf("未找到入池实例: %+v", instances.Instances)
	}
	extracted, err := runtime.ExtractTimeline(ctx, simulator.ReplayExtractRequest{InstanceID: selected})
	if err != nil {
		t.Fatal(err)
	}
	var timeline struct {
		SchemaVersion string                      `json:"schemaVersion"`
		InstanceID    string                      `json:"instanceId"`
		Events        []matchsystem.TimelineEvent `json:"events"`
	}
	if err := json.Unmarshal([]byte(extracted.TimelineJSON), &timeline); err != nil {
		t.Fatal(err)
	}
	timeline.Events[1].OffsetNS = 0
	encoded, err := json.Marshal(timeline)
	if err != nil {
		t.Fatal(err)
	}
	start := int64(0)
	request := simulator.ReplayRequest{TimelineJSON: string(encoded), TargetRuleID: "1", Schedule: &simulator.ReplaySchedule{IntervalMS: 200, MaxCallsPerRound: 10, StartOffsetMS: &start}}
	requestData, _ := json.Marshal(request)
	handler := NewHandler(NewSimulatorAdapter(runtime))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/replay/run", bytes.NewReader(requestData)))
	var result simulator.ReplayResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusOK || result.Status != "completed" || result.Schedule == nil || result.Schedule.IntervalMS != 200 || result.Rounds != 1 || result.Calls != 1 || result.Matches != 1 {
		t.Fatalf("调度回放响应异常: status=%d, body=%s", recorder.Code, recorder.Body.String())
	}
	if len(result.Events) != 3 || result.Events[1].SourceSequence != "2" || result.Events[2].CallInRound != 1 || result.Events[2].SourceSequence != "" {
		t.Fatalf("调度事件身份异常: %+v", result.Events)
	}
	request.Schedule.IntervalMS = 0
	requestData, _ = json.Marshal(request)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/replay/run", bytes.NewReader(requestData)))
	if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), "INVALID_SCHEDULE") {
		t.Fatalf("无效调度未返回 422: status=%d, body=%s", recorder.Code, recorder.Body.String())
	}
}

func (f *replayFakeService) ExtractTimeline(_ context.Context, request simulator.ReplayExtractRequest) (simulator.ReplayExtractResult, error) {
	f.extractRequest = request
	return simulator.ReplayExtractResult{Instances: []simulator.ReplayInstance{}, TimelineJSON: f.timeline}, f.err
}

func (f *replayFakeService) ReplayTimeline(_ context.Context, request simulator.ReplayRequest) (simulator.ReplayResult, error) {
	f.replayRequest = request
	return simulator.ReplayResult{InstanceID: "node", TargetRuleID: request.TargetRuleID, Status: "interrupted", InterruptedAt: "18446744073709551615", Error: "conflict", Events: []simulator.ReplayEventResult{}}, f.err
}

func TestReplayHTTPPreservesRawTimelineAndReportsInterruption(t *testing.T) {
	timeline := `{"sequence":18446744073709551615,"value":-9223372036854775808}`
	service := &replayFakeService{timeline: timeline}
	handler := NewHandler(service)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/replay/extract", strings.NewReader(`{"logs":"","instanceId":"node"}`)))
	var extracted simulator.ReplayExtractResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &extracted); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusOK || service.extractRequest.Logs == nil || *service.extractRequest.Logs != "" || extracted.TimelineJSON != timeline {
		t.Fatalf("extract status=%d request=%#v result=%#v", recorder.Code, service.extractRequest, extracted)
	}
	request, err := json.Marshal(simulator.ReplayRequest{TimelineJSON: extracted.TimelineJSON, TargetRuleID: "18446744073709551615"})
	if err != nil {
		t.Fatal(err)
	}
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/replay/run", strings.NewReader(string(request))))
	if recorder.Code != http.StatusOK || service.replayRequest.TimelineJSON != timeline || service.replayRequest.TargetRuleID != "18446744073709551615" || !strings.Contains(recorder.Body.String(), `"status":"interrupted"`) || !strings.Contains(recorder.Body.String(), `"interruptedAt":"18446744073709551615"`) {
		t.Fatalf("replay status=%d request=%#v body=%s", recorder.Code, service.replayRequest, recorder.Body.String())
	}
}

func TestReplayHTTPRejectsInvalidRequestsAndSupportsOptionalService(t *testing.T) {
	for _, path := range []string{"/api/v1/replay/extract", "/api/v1/replay/run"} {
		recorder := httptest.NewRecorder()
		NewHandler(&fakeService{}).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`)))
		if recorder.Code != http.StatusNotImplemented {
			t.Fatalf("%s optional service status=%d", path, recorder.Code)
		}
		body := `{"instanceId":"node"}`
		if strings.HasSuffix(path, "/run") {
			body = `{"targetRuleId":"1"}`
		}
		recorder = httptest.NewRecorder()
		NewHandler(&replayFakeService{}, WithMaxBodyBytes(8)).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s body limit status=%d", path, recorder.Code)
		}
		recorder = httptest.NewRecorder()
		NewHandler(&replayFakeService{}).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s method status=%d", path, recorder.Code)
		}
	}
}
