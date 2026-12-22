# OpenAI GPT Live Agent Config

> **When to Read This:** Load this document when changing the Go GPT Live agent, greeting, credentials, or session options.

The backend integration lives in `server/agent.go`. `newAgentService` reads the Agora credentials and `OPENAI_API_KEY`, then constructs the v3 client. No area is set: the SDK defaults to the global host `https://agents.api.agora.io`.

```go
client := agentkit.NewAgoraClient(agentkit.AgoraClientOptions{
    AppID:          appID,
    AppCertificate: certificate,
})

agent := agentkit.NewAgent(
    client,
    agentkit.WithInstructions(instructions),
    agentkit.WithGreeting(greeting),
    agentkit.WithMessages(priorMessages),
).WithMllm(vendors.NewOpenAIGPTLive(vendors.OpenAIGPTLiveOptions{
    APIKey: openAIAPIKey,
    Model:  "gpt-live-1",
    Voice:  "cedar",
}))
```

`NewOpenAIGPTLive` emits `agent.pipeline.mllm` with `vendor: "openai_gpt_live"`, `model: "gpt-live-1"`, `url: wss://api.openai.com/v1/live/sessions`, a BYOK `credential`, and `params.voice`. The SDK sets `pipeline.mode: "realtime"`. GPT Live owns turn detection; the SDK drops any `turn_detection` passed to it. Do not add `WithStt`, `WithLlm`, or `WithTts` to this demo.

Required server environment:

```bash
AGORA_APP_ID=...
AGORA_APP_CERTIFICATE=...
OPENAI_API_KEY=...
```

`AGENT_GREETING` and `AGENT_INSTRUCTIONS` are optional. Instructions are persistent behavior guidance; the greeting is only the first spoken turn. `AGENT_PRIOR_MESSAGES` accepts a JSON array of user/assistant text turns and is sent as `agent.messages`, separately from the instructions. Session UIDs remain strings on the wire and `RemoteUIDs` remains an array. Session options are `IdleTimeout: 30`, `MaxDuration: 3600`, and `AudioScenario: "chorus"` (sent as `transport.audio_scenario`). Started sessions are stored in a process-local map by session ID. Stop calls the retained session; if there is none, or it fails, it stops by ID through `client.Sessions.Stop`. 404 and 409 `TaskNotRunning` / `TaskConflict` count as already stopped.

Run `go test ./...` in `server/` and `make build` at the repo root after changes.
