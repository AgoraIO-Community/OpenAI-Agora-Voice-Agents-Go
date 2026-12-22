# Build an OpenAI GPT Live voice agent with Go

Use Agora's Go SDK to place an OpenAI GPT Live voice agent in an Agora channel. GPT Live handles speech input, reasoning, and speech output as one MLLM stage. The included browser client publishes microphone audio and displays transcripts, agent state, and latency metrics.

| Item | Value |
| --- | --- |
| SDK | `github.com/AgoraIO/agora-agents-go/v3@v3.0.0` |
| Provider | `openai_gpt_live` |
| Model | `gpt-live-1` |
| Voice | `cedar` |
| Backend | Go and Gin |
| Web client | Next.js |

## Prerequisites

- Go 1.23 or newer
- Node.js 22 or newer
- [pnpm](https://pnpm.io/installation)
- GNU Make
- [Agora CLI](https://github.com/AgoraIO/cli)
- An Agora project with an App ID and App Certificate
- An OpenAI API key with GPT Live access

## Run the recipe

Clone the repository and install its dependencies:

```bash
git clone git@github.com:AgoraIO-Community/OpenAI-Agora-Voice-Agents-Go.git
cd OpenAI-Agora-Voice-Agents-Go
make setup
```

Use the Agora CLI to select a project and write its credentials to `server/.env`:

```bash
agora login
agora project use <your-project-name-or-id>
agora project env write server/.env --template standard
```

Add your OpenAI key to `server/.env`:

```dotenv
OPENAI_API_KEY=your_openai_api_key
```

Start the Gin backend and Next.js client:

```bash
make dev
```

Open [http://localhost:3000](http://localhost:3000), allow microphone access, and select **Start conversation**.

## Configure GPT Live

The following function is a complete SDK example. Pass the channel and UIDs used by the browser, retain the returned session, and stop it when the call ends.

```go
package main

import (
	"context"
	"os"

	"github.com/AgoraIO/agora-agents-go/v3/agentkit"
	"github.com/AgoraIO/agora-agents-go/v3/agentkit/vendors"
)

func startAgent(
	ctx context.Context,
	channel string,
	agentUID string,
	userUID string,
) (string, *agentkit.AgentSession, error) {
	// Area is optional. The default host is https://agents.api.agora.io.
	client := agentkit.NewAgoraClient(agentkit.AgoraClientOptions{
		AppID:          os.Getenv("AGORA_APP_ID"),
		AppCertificate: os.Getenv("AGORA_APP_CERTIFICATE"),
	})

	idleTimeout := 30
	maxDuration := 3600

	// GPT Live owns turn detection, so the agent sets no turn detection config.
	agent := agentkit.NewAgent(
		client,
		agentkit.WithInstructions("You are a concise and helpful voice assistant."),
		agentkit.WithGreeting("Hello! How can I help?"),
		agentkit.WithMessages([]agentkit.Message{
			{Role: "user", Content: "My name is Arlene."},
			{Role: "assistant", Content: "Nice to meet you, Arlene."},
		}),
	).WithMllm(vendors.NewOpenAIGPTLive(vendors.OpenAIGPTLiveOptions{
		APIKey: os.Getenv("OPENAI_API_KEY"),
		Model:  "gpt-live-1",
		Voice:  "cedar",
	}))

	session := agent.CreateSession(agentkit.CreateSessionOptions{
		Channel:       channel,
		AgentUID:      agentUID,
		RemoteUIDs:    []string{userUID},
		IdleTimeout:   &idleTimeout,
		MaxDuration:   &maxDuration,
		AudioScenario: "chorus",
	})
	sessionID, err := session.Start(ctx)
	if err != nil {
		return "", nil, err
	}
	return sessionID, session, nil
}
```

The complete sample generates an RTC+RTM client token before starting the agent; the SDK mints the agent token itself. The browser and agent join the same channel with different UIDs, and `RemoteUIDs` identifies the browser user whose audio the agent should process.

## Customize the conversation

| Go option | Request field | Purpose |
| --- | --- | --- |
| `agentkit.WithInstructions` | `agent.instructions` | Persistent system instructions |
| `agentkit.WithGreeting` | `agent.greeting.text` | Requested opening line |
| `agentkit.WithMessages` | `agent.messages` | Prior user and assistant turns |
| `OpenAIGPTLiveOptions.Voice` | `agent.pipeline.mllm.params.voice` | Output voice |
| `OpenAIGPTLiveOptions.APIKey` | `agent.pipeline.mllm.credential.fields.api_key` | BYOK OpenAI key |

Use instructions for system behavior and `Messages` to continue an earlier conversation. Keep credentials and conversation history on the server.

## Stop the agent

Retain the session returned by `startAgent` and stop it when the call ends:

```go
err := session.Stop(context.Background())
```

For a multi-instance deployment, store lifecycle ownership in shared state or route start and stop requests to the same instance.

## Verify the project

```bash
make test
make verify-web
```

See the [project README](../../README.md) for architecture, deployment, configuration options, and troubleshooting.
