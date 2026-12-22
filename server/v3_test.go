package main

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/AgoraIO/agora-agents-go/v3/core"
)

// tokenServices maps AccessToken2 service type to account (RTC = 1, RTM = 2, ConvoAI = 9).
func tokenServices(t *testing.T, token string) map[uint16]string {
	t.Helper()
	if !strings.HasPrefix(token, "007") {
		t.Fatalf("expected an AccessToken2 token, got %q", token)
	}
	compressed, err := base64.StdEncoding.DecodeString(token[3:])
	if err != nil {
		t.Fatalf("decode token: %v", err)
	}
	reader, err := zlib.NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatalf("inflate token: %v", err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("inflate token: %v", err)
	}
	offset := 0
	u16 := func() uint16 {
		value := binary.LittleEndian.Uint16(data[offset:])
		offset += 2
		return value
	}
	raw := func() []byte {
		size := int(u16())
		offset += size
		return data[offset-size : offset]
	}
	raw()        // signature
	raw()        // app ID
	offset += 12 // issued, expiry, salt
	services := map[uint16]string{}
	for count := u16(); count > 0; count-- {
		serviceType := u16()
		offset += 6 * int(u16()) // uint16 key + uint32 expiry per privilege
		if serviceType == 1 {
			raw() // channel
		}
		account := ""
		if serviceType == 1 || serviceType == 2 {
			account = string(raw())
		}
		services[serviceType] = account
	}
	return services
}

func TestGenerateConfigTokenIsRTCAndRTMOnly(t *testing.T) {
	service := &agentService{
		appID:       "0123456789abcdef0123456789abcdef",
		certificate: "fedcba9876543210fedcba9876543210",
	}
	config, err := service.generateConfig("room", 4321)
	if err != nil {
		t.Fatalf("generateConfig returned error: %v", err)
	}
	got := tokenServices(t, config.Token)
	// The client token must not carry the ConvoAI service (9), which authenticates REST calls.
	if len(got) != 2 || got[1] != "4321" || got[2] != "4321" {
		t.Fatalf("expected RTC and RTM services for 4321 only, got %v", got)
	}
}

func TestSessionAlreadyStopped(t *testing.T) {
	apiError := func(status int, body string) error {
		return core.NewAPIError(status, http.Header{}, errors.New(body))
	}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"not found", apiError(http.StatusNotFound, `{"reason":"TaskNotFound"}`), true},
		{"not running", apiError(http.StatusConflict, `{"reason":"TaskNotRunning"}`), true},
		{"stopping", apiError(http.StatusConflict, `{"reason":"TaskConflict"}`), true},
		{"other conflict", apiError(http.StatusConflict, `{"reason":"IdempotencyKeyConflict"}`), false},
		{"server error", apiError(http.StatusInternalServerError, `{"reason":"InternalError"}`), false},
		{"transport error", errors.New("connection reset"), false},
		{"nil", nil, false},
	}
	for _, tc := range cases {
		if got := sessionAlreadyStopped(tc.err); got != tc.want {
			t.Errorf("%s: sessionAlreadyStopped = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestStartAndStopUseEphemeralSessionAPI runs the real SDK against a local Platform API stub.
func TestStartAndStopUseEphemeralSessionAPI(t *testing.T) {
	t.Setenv("AGENT_PRIOR_MESSAGES", `[{"role":"user","content":"My name is Arlene."}]`)
	var mu sync.Mutex
	requests := map[string]map[string]any{}
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		requests[r.Method+" "+r.URL.Path] = body
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, ":stop") {
			if strings.Contains(r.URL.Path, "/gone:") {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"reason":"TaskNotRunning"}`))
				return
			}
			_, _ = w.Write([]byte(`{"agent_session_id":"sess-1","status":"stopping","create_ts":1,"stop_ts":null,"failure":null}`))
			return
		}
		_, _ = w.Write([]byte(`{"agent_session_id":"sess-1","status":"STARTING","create_ts":1}`))
	}))
	defer stub.Close()

	t.Setenv("AGORA_AGENTS_V3_BASE_URL", stub.URL)
	t.Setenv("AGORA_APP_ID", "0123456789abcdef0123456789abcdef")
	t.Setenv("AGORA_APP_CERTIFICATE", "fedcba9876543210fedcba9876543210")
	t.Setenv("OPENAI_API_KEY", "test-openai-api-key")
	service, err := newAgentService()
	if err != nil {
		t.Fatalf("newAgentService returned error: %v", err)
	}

	result, err := service.start("room", 111, 222)
	if err != nil {
		t.Fatalf("start returned error: %v", err)
	}
	if result.AgentID != "sess-1" {
		t.Fatalf("expected session ID sess-1, got %q", result.AgentID)
	}

	prefix := "POST /conversational-ai/v1/projects/0123456789abcdef0123456789abcdef/sessions"
	body, ok := requests[prefix+"/ephemeral"]
	if !ok {
		t.Fatalf("expected an ephemeral session start, got %v", keys(requests))
	}
	if dump, err := json.MarshalIndent(body, "", "  "); err == nil && testing.Verbose() {
		t.Logf("start body: %s", dump)
	}
	agent, _ := body["agent"].(map[string]any)
	greeting, _ := agent["greeting"].(map[string]any)
	if greeting["text"] != defaultGreeting {
		t.Fatalf("expected the default greeting, got %v", agent["greeting"])
	}
	if agent["instructions"] != defaultInstructions {
		t.Fatalf("expected the default instructions, got %v", agent["instructions"])
	}
	if messages, _ := agent["messages"].([]any); len(messages) != 1 {
		t.Fatalf("expected one prior message, got %v", agent["messages"])
	}
	pipeline, _ := agent["pipeline"].(map[string]any)
	for _, stage := range []string{"stt", "llm", "tts", "turn_detection"} {
		if _, found := pipeline[stage]; found {
			t.Fatalf("GPT Live pipeline must not contain %s: %v", stage, pipeline)
		}
	}
	mllm, _ := pipeline["mllm"].(map[string]any)
	if mllm["vendor"] != "openai_gpt_live" || mllm["model"] != "gpt-live-1" || mllm["url"] != "wss://api.openai.com/v1/live/sessions" {
		t.Fatalf("unexpected mllm: %v", mllm)
	}
	credential, _ := mllm["credential"].(map[string]any)
	fields, _ := credential["fields"].(map[string]any)
	if credential["mode"] != "byok" || fields["api_key"] != "test-openai-api-key" {
		t.Fatalf("expected a BYOK OpenAI credential, got %v", mllm["credential"])
	}
	if params, _ := mllm["params"].(map[string]any); params["voice"] != "cedar" {
		t.Fatalf("expected voice cedar, got %v", mllm["params"])
	}
	transport, _ := body["transport"].(map[string]any)
	if transport["channel"] != "room" || transport["uid"] != "111" || transport["audio_scenario"] != "chorus" {
		t.Fatalf("unexpected transport: %v", transport)
	}
	if subscribers, _ := transport["subscribe_uids"].([]any); len(subscribers) != 1 || subscribers[0] != "222" {
		t.Fatalf("expected subscribe_uids [222], got %v", transport["subscribe_uids"])
	}
	agentToken, _ := transport["token"].(string)
	if services := tokenServices(t, agentToken); len(services) != 3 || services[2] != "111" {
		t.Fatalf("expected an RTC + RTM + ConvoAI agent token for 111, got %v", services)
	}
	lifecycle, _ := body["lifecycle"].(map[string]any)
	if lifecycle["idle_timeout_ms"] != float64(30000) || lifecycle["max_duration_ms"] != float64(3600000) {
		t.Fatalf("unexpected lifecycle: %v", lifecycle)
	}

	if err := service.stop("sess-1"); err != nil {
		t.Fatalf("stop returned error: %v", err)
	}
	if _, ok := requests[prefix+"/sess-1:stop"]; !ok {
		t.Fatalf("expected a session stop, got %v", keys(requests))
	}
	// A session this process never started, already stopped server-side, still stops cleanly.
	if err := service.stop("gone"); err != nil {
		t.Fatalf("stop of a finished session returned error: %v", err)
	}
	if _, ok := requests[prefix+"/gone:stop"]; !ok {
		t.Fatal("expected direct stop by session ID without a local handle")
	}
}

// The SDK must reach the production host at /v1/projects when no override is set.
func TestDefaultHostIsProduction(t *testing.T) {
	t.Setenv("AGORA_AGENTS_V3_BASE_URL", "")
	var got string
	original := http.DefaultClient.Transport
	http.DefaultClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		got = r.Method + " " + r.URL.String()
		return nil, errors.New("offline")
	})
	t.Cleanup(func() { http.DefaultClient.Transport = original })
	t.Setenv("AGORA_APP_ID", "0123456789abcdef0123456789abcdef")
	t.Setenv("AGORA_APP_CERTIFICATE", "fedcba9876543210fedcba9876543210")
	t.Setenv("OPENAI_API_KEY", "test-openai-api-key")
	service, err := newAgentService()
	if err != nil {
		t.Fatalf("newAgentService returned error: %v", err)
	}
	if err := service.stop("sess-1"); err == nil {
		t.Fatal("expected the failed stop to be reported")
	}
	if want := "POST https://agents.api.agora.io/v1/projects/0123456789abcdef0123456789abcdef/sessions/sess-1:stop"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

// Values over the channel and UID limits get a 400 before any request to the API.
func TestStartRejectsValuesOverRTCLimits(t *testing.T) {
	var calls int
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer stub.Close()
	t.Setenv("AGORA_AGENTS_V3_BASE_URL", stub.URL)
	t.Setenv("AGORA_APP_ID", "0123456789abcdef0123456789abcdef")
	t.Setenv("AGORA_APP_CERTIFICATE", "fedcba9876543210fedcba9876543210")
	t.Setenv("OPENAI_API_KEY", "test-openai-api-key")
	service, err := newAgentService()
	if err != nil {
		t.Fatalf("newAgentService returned error: %v", err)
	}
	router := newRouter(service)
	cases := []struct{ body, detail string }{
		{`{"channelName":"` + strings.Repeat("c", 65) + `","rtcUid":1,"userUid":2}`, errChannelNameTooLong},
		{`{"channelName":"room","rtcUid":2147483648,"userUid":2}`, errAgentUIDTooLarge},
		{`{"channelName":"room","rtcUid":1,"userUid":2147483648}`, errUserUIDTooLarge},
		// Numeric strings are not accepted at all, whatever their size.
		{`{"channelName":"room","rtcUid":"2147483648","userUid":2}`, "Invalid request body"},
		{`{"channelName":"room","rtcUid":1,"userUid":99999999999999999999}`, "Invalid request body"},
	}
	for _, tc := range cases {
		request := httptest.NewRequest(http.MethodPost, "/startAgent", strings.NewReader(tc.body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		var payload map[string]any
		_ = json.Unmarshal(response.Body.Bytes(), &payload)
		if response.Code != http.StatusBadRequest || payload["detail"] != tc.detail {
			t.Errorf("%s: got %d %s, want 400 %q", tc.body, response.Code, response.Body.String(), tc.detail)
		}
	}
	for _, query := range []string{"?channel=" + strings.Repeat("c", 65), "?uid=2147483648", "?uid=99999999999999999999"} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/get_config"+query, nil))
		if response.Code != http.StatusBadRequest {
			t.Errorf("get_config%s: got %d %s, want 400", query, response.Code, response.Body.String())
		}
	}
	if _, err := service.generateConfig(strings.Repeat("c", 64), 2147483647); err != nil {
		t.Fatalf("expected values at the limits to be accepted: %v", err)
	}
	if calls != 0 {
		t.Fatalf("values over the limits reached the API %d times", calls)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func keys(m map[string]map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
