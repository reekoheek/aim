# aim

AI Management Server — lightweight LLM proxy with multi-model support. Forwards requests to OpenAI- and Anthropic-compatible APIs, and runs local servers such as llama.cpp's llama-server, stable-diffusion.cpp's sd-server or loom on demand.

## Quick Start

```bash
make build                       # or: go build -o bin/aim ./cmd/aim/
./bin/aim serve                  # loads .aim.yaml from CWD
./bin/aim serve -c path/to/config.yaml
```

### Migrating from `aim-server`

The `aim-server` binary is now `aim`, and the server is started by the `serve` subcommand. Running `aim` without a subcommand only prints help. Update any systemd unit accordingly:

```diff
-ExecStart=/path/to/aim-server -c /path/to/config.yaml
+ExecStart=/path/to/aim serve -c /path/to/config.yaml
```

## Configuration

Create `.aim.yaml` in your working directory. A provider says where models run, a model says what to run or which upstream model to ask for:

```yaml
aim:                                   # optional, the values below except cors_origins are the defaults
  host: 0.0.0.0
  port: 8080
  idle_timeout: 300                    # seconds of inactivity before a local server is stopped, 0 = never
  cors_origins:                        # browser origins allowed to call aim (default: none, CORS off)
    - http://localhost:3000

middlewares:
  llama-slot-cache:                    # optional, the values below except path are the defaults
    path: /var/cache/aim/slots         # default: <user cache dir>/aim/slots
    expiration: 1h                     # 0 = never expire
    max_files: 3                       # 0 = no limit

templates:                             # optional, argument lists shared by local models
  llama: [
    "--host", "${HOST}",
    "--port", "${PORT}",
    "--offline",
    "--no-ui",
    "--no-cors-credentials",
    "--cors-origins", "localhost",
    "--log-colors", "off",
    "-ngl", "999",
    "-fa", "on",
  ]
  spec-mtp: [
    "--spec-type", "draft-mtp",
    "--spec-draft-n-max", "3",
  ]

providers:
  local-big:                           # one running server at a time
    type: local
  local-small:                         # runs side by side with local-big
    type: local
    idle_timeout: 0                    # overrides aim.idle_timeout
  openai:
    type: openai
    api_key: sk-your-key
  anthropic:
    type: anthropic
    api_key: sk-ant-your-key
  google:
    type: google
    api_key: your-gemini-key
  banyu-minipc:                        # another aim or llama-server
    type: llama.cpp
    base_url: http://banyu-minipc:8080/v1

models:
  qwen3.6-35b:
    type: [chat-completion, anthropic]
    provider: local-big
    bin: llama-server
    middlewares: [llama-slot-cache]
    template: [llama, spec-mtp]
    args: [
      "-hf", "byteshape/Qwen3.6-35B-A3B-MTP-GGUF",
      "-hff", "Qwen3.6-35B-A3B-IQ4_XS-4.19bpw.gguf",
      "-np", "2",
      "-c", "256000",  # 2 slots of 128000 tokens each
      "--temp", "0.6",
      "--top-k", "20",
    ]
  openai/gpt-4:
    type: chat-completion
    provider: openai
    model: gpt-4
  anthropic/claude-sonnet:
    type: anthropic
    provider: anthropic
    model: claude-sonnet-5-5
  banyu-minipc/julia-1:
    type: systemone
    provider: banyu-minipc
    model: julia-1
```

A config that does not match this format (an unknown field, a missing provider or template, a negative number, …) stops aim at startup with an error.

### Models

`type` is one value or a list, and decides which endpoints serve the model:

| `type` | Endpoints |
|--------|-----------|
| `chat-completion` | `/v1/chat/completions` |
| `anthropic` | `/v1/messages`, `/v1/messages/count_tokens` |
| `systemone` | `/v1/systemone` |
| `image` | `/v1/images/generations`, `/v1/images/edits` |

`model` is the name sent upstream. Without it the request body is passed on unchanged, so the upstream sees the name the client asked for. The `multipart/form-data` body of `/v1/images/edits` is never changed.

### Providers

| `type` | Model types | Default `base_url` |
|--------|-------------|--------------------|
| `local` | all | none, aim runs the server itself |
| `openai` | `chat-completion` | `https://api.openai.com/v1` |
| `google` | `chat-completion` | `https://generativelanguage.googleapis.com/v1beta/openai` |
| `anthropic` | `anthropic` | `https://api.anthropic.com/v1` |
| `llama.cpp` | `chat-completion`, `anthropic`, `systemone` | none, must be set |

- **`base_url` includes the API version**, such as `/v1`, and has no trailing slash. aim adds `/chat/completions`, `/messages`, `/messages/count_tokens` or `/systemone` to it.
- `api_key` is sent as `X-Api-Key` for messages and as `Authorization: Bearer` for the rest; without `api_key` neither header is sent. The client's own `Authorization` and `X-Api-Key` never reach an external provider.
- The query string and all other headers are passed upstream as-is, and so are the upstream's response headers.

### CORS

`cors_origins` turns on CORS for browser clients. Each entry is an exact origin (`scheme://host[:port]`, no path or trailing slash) or `*` for any origin; anything else stops aim at startup. A request from a listed origin gets `Access-Control-Allow-Origin`, and its `OPTIONS` preflight is answered by aim (methods `POST, OPTIONS`, the requested headers allowed, cached for 10 minutes). Credentials are never allowed. Without `cors_origins` (or with an empty list) aim sends no CORS headers and preflights get `405`, so browsers on other origins are blocked. `Access-Control-*` headers from upstreams (including llama-server) are never passed through.

### Local models

A model on a `local` provider is a server that aim starts on demand. A provider runs one server at a time: a request for another model on the same provider waits for the requests in flight, stops the running server and starts its own. Models on different `local` providers run side by side.

| Field | Default | Description |
|-------|---------|-------------|
| `bin` | required | Program to run, looked up in `PATH` |
| `template` | none | One template name or a list, put before `args` in that order |
| `args` | none | Arguments, one item per flag or value |
| `port` | derived from the model name | Port the server listens on, always on `127.0.0.1` |
| `env` | none | Environment variables of this server, as `NAME: "value"`. They override aim's own |
| `health_path` | `/health` | Answers 200 once the server is ready |
| `start_timeout` | 30 | Seconds to wait until the server is ready, 0 = no limit |
| `middlewares` | none | `llama-slot-cache`, see below |

- Every flag and every value is an item of its own: `"-np"` and `"2"`, not `"-np 2"`.
- aim sets two environment variables for every server, whatever its `bin`: `HOST` (`127.0.0.1`) and `PORT`. A server that does not read them itself takes them through its arguments, as in `"--port"`, `"${PORT}"`.
- `${NAME}` in `template` and `args` is replaced with the environment variable the server gets: from its `env`, else `HOST` and `PORT` as above, else from aim's own environment. Values of `env` can use `${NAME}` too, for example `PATH: "/opt/bin:${PATH}"`. `PORT` cannot be set in `env`, use `port`. A variable that is not set stops aim at startup. Write `$${NAME}` for a literal `${NAME}`; `$NAME` and `~` are passed as-is.
- aim adds no arguments of its own, apart from those of a middleware. For llama-server you probably want `--offline --no-ui --no-cors-credentials --cors-origins localhost --log-colors off`, as in the `llama` template above.
- Under systemd `~/.local/bin` is usually not on `PATH`: set `bin` to an absolute path, or add `Environment=PATH=/home/me/.local/bin:/usr/bin:/bin` to the unit.
- When a server has to stop, aim interrupts it and kills it after 30 seconds.

#### llama-server

`-c` is the context of all slots together: `-np 2 -c 256000` gives every slot 128000 tokens. Without `-c` llama-server picks the size itself.

llama-server also applies the `[*]` section of `~/.config/llama.cpp/config.ini` (or `$XDG_CONFIG_HOME/llama.cpp/config.ini`, `/etc/llama.cpp/config.ini`) to every run, including the ones aim starts.

#### llama-slot-cache

This middleware keeps llama-server's KV cache per session, in its slots and on disk, so a conversation continues without being computed again after another session or model took its place. It works for chat and messages requests.

A session is the `X-Session-Affinity` header, else Claude Code's `X-Claude-Code-Session-Id`; requests with neither share one session, and a request that also carries `X-Claude-Code-Agent-Id` is a session of its own, so each subagent gets its own slot. A session keeps its slot while it is in use. A session that has no slot takes an empty one, or else the least recently used free slot: that slot's session is saved as a `.bin` file under `path`, and the incoming session is restored from its file. Every unsaved slot is also saved before the server stops. Requests wait while every slot is busy; a request whose session already holds a busy slot waits for that slot and is served before other waiting requests.

- `-np` (or `--parallel`) in the arguments sets the number of slots; without it aim uses one. Always write it for llama-server, which picks its own count otherwise
- it also works for servers with the same slot API that take `--slot-save-path`, such as shifter
- the middleware sets `--slot-save-path` itself, so writing it is an error. So are `-kvu`, `--kv-unified`, `-no-kvu`, `--no-kv-unified` and `--kv-unified-per-slot`: with a unified KV pool llama-server purges idle slots to make room, which throws away the sessions aim keeps in them
- files unused for longer than `expiration` are deleted, and only the `max_files` most recently used are kept. A file counts as used when it is saved or when its session is requested again. Both limits apply after a session switch, on startup and then periodically (every `expiration`, at most hourly)

#### sd-server

[stable-diffusion.cpp](https://github.com/leejet/stable-diffusion.cpp)'s `sd-server` has no `/health`, so point `health_path` at `/v1/models`. It loads the model before it listens, so large models may need a higher `start_timeout`:

```yaml
models:
  flux-schnell:
    type: image
    provider: local-big
    bin: sd-server
    health_path: /v1/models
    start_timeout: 300
    args: [
      "--listen-ip", "${HOST}",
      "--listen-port", "${PORT}",
      "--diffusion-model", "/models/flux1-schnell-q4_k.gguf",
      "--vae", "/models/ae.safetensors",
      "--clip_l", "/models/clip_l.safetensors",
      "--t5xxl", "/models/t5xxl_fp16.safetensors",
      "--cfg-scale", "1.0",
      "--steps", "4",
      "--offload-to-cpu",
    ]
```

#### loom

Set `model` to the id loom serves:

```yaml
models:
  muse-glimmer-loom:
    type: chat-completion
    provider: local-big
    model: muse-glimmer-1.5
    bin: loom-serve
    start_timeout: 120
    args: [
      "--model=/path/to/glimmer.json",
      "--device=amdgpu",
      "--listen=${HOST}:${PORT}",
    ]
```

## Usage

### Proxy endpoint

```bash
curl -X POST http://localhost:8080/v1/chat/completions \
  -H "Content-Type: application/json" \
  -d '{"model": "qwen3.6-35b", "messages": [{"role": "user", "content": "Hello!"}]}'
```

### Decision endpoint

`/v1/systemone` serves llama.cpp decision models (Julia-1, Kev-4B, …):

```bash
curl -X POST http://localhost:8080/v1/systemone \
  -H "Content-Type: application/json" \
  -d '{"model": "julia-1", "state": "Customer: I was charged twice.", "questions": {"route": {"type": "choice", "instructions": "Which team?", "criteria": {"billing": "payments", "shipping": "delivery"}}}}'
```

- `model` and a non-empty `questions` object are required; everything else is passed to the upstream as-is. There is no streaming.
- the model needs `type: systemone`. A llama-server model that is not a decision model answers 501.
- llama-server picks the slots for decision requests itself, so `-np` only sets how many questions run in parallel

```yaml
models:
  julia-1:
    type: systemone
    provider: local-small
    bin: llama-server
    template: llama
    args: [
      "-hf", "ggml-org/Julia-1-GGUF:Q8_0",
      "-np", "8",
      "-c", "16384",
    ]
```

### Messages endpoint

`/v1/messages` and `/v1/messages/count_tokens` serve the Anthropic Messages API:

```bash
curl -X POST http://localhost:8080/v1/messages \
  -H "Content-Type: application/json" \
  -H "anthropic-version: 2023-06-01" \
  -d '{"model": "anthropic/claude-sonnet", "max_tokens": 1024, "messages": [{"role": "user", "content": "Hello!"}]}'
```

- `model` is required; the body, the query string and every header (`anthropic-version`, `anthropic-beta`, …) are passed as-is
- the model needs `type: anthropic`. An external provider gets its `api_key` as `X-Api-Key`; a local llama-server serves the same API itself, with the slot cache when the model uses `llama-slot-cache`
- `count_tokens` starts a local model when needed but takes no slot
- errors aim writes itself use Anthropic's shape, `{"type":"error","error":{"type":"invalid_request_error" or "api_error","message":"…"}}`; errors from the provider or from a local server (llama-server answers in OpenAI's shape) are passed through unchanged

### Images endpoint

`/v1/images/generations` and `/v1/images/edits` serve models of `type: image` through sd-server's OpenAI-compatible images API:

```bash
curl -X POST http://localhost:8080/v1/images/generations \
  -H "Content-Type: application/json" \
  -d '{"model": "flux-schnell", "prompt": "a lighthouse at dusk", "size": "1024x1024"}'

curl -X POST http://localhost:8080/v1/images/edits \
  -F model=flux-schnell -F prompt="make it night" -F image=@input.png
```

- `model` is required: in the JSON body for `generations`, as a form field for `edits` (which must be `multipart/form-data`)
- the body, its `Content-Type`, the query string and the headers are passed to sd-server as-is. Images come back as `b64_json`; there is no streaming
- sd-server's `/sdapi/v1/*` and `/sdcpp/v1/*` APIs are not served

### With Claude Code

```bash
export ANTHROPIC_BASE_URL=http://localhost:8080
export ANTHROPIC_API_KEY=any-value              # aim sends the provider's key itself
export ANTHROPIC_MODEL=qwen3.6-35b               # an aim model selector
export ANTHROPIC_DEFAULT_HAIKU_MODEL=qwen3.6-35b
export CLAUDE_CODE_MAX_CONTEXT_TOKENS=128000     # context of one slot; Claude Code assumes 200000 otherwise
export CLAUDE_CODE_MAX_OUTPUT_TOKENS=16000
claude
```

- Claude Code asks for `ANTHROPIC_MODEL` and, for background calls, `ANTHROPIC_DEFAULT_HAIKU_MODEL`. Point both at the same local model: a `local` provider runs one model at a time, so a different haiku model on the same provider makes it switch models for every background call.
- Claude Code compacts the conversation only on Anthropic's "prompt is too long" error, which llama-server does not send. Set `CLAUDE_CODE_MAX_CONTEXT_TOKENS` to the context of one slot (`-c` divided by `-np`) so it compacts before the context is full (`CLAUDE_CODE_AUTO_COMPACT_WINDOW` moves that point, 100000 at the lowest), and keep `CLAUDE_CODE_MAX_OUTPUT_TOKENS` well below that.
- with an `anthropic` provider that rejects Anthropic's newest beta fields, set `CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS=1`

### With OpenAI SDK (Python)

```python
from openai import OpenAI

client = OpenAI(base_url="http://localhost:8080/v1", api_key="any-value")
response = client.chat.completions.create(model="qwen3.6-35b", messages=[{"role": "user", "content": "Hello!"}], stream=True)
```

## Platform

Native support for **Linux**, **macOS**, and **Windows**. Pure Go, no `cgo`, no OS-specific dependencies.

## CLI

| Command | Description |
|---------|-------------|
| `aim serve` | Start the server |
| `aim --version` | Show version |
| `aim --help` | Show help |

`aim serve` flags:

| Flag | Description |
|------|-------------|
| `-c, --config` | Config file path (default: `.aim.yaml` in CWD) |
| `-h, --help` | Show help |

## Structure

```
aim/
├── cmd/aim/                        # CLI: `aim serve`
├── internal/cors/                  # CORS handling
├── internal/logger/                # Logging
├── pkg/config/                     # YAML config: schema, defaults, validation
├── pkg/lane/                       # One running process per lane, swaps and idle stop
├── pkg/process/                    # Starting, watching and stopping a server process
├── pkg/middleware/                 # Hooks around a local server
│   └── llamaslotcache/             # llama-slot-cache
├── pkg/provider/                   # Builds the strategy of every model from the config
├── pkg/router/                     # HTTP handlers per API
└── pkg/strategy/                   # How a request is served
    ├── local/                      # By a server aim runs
    ├── remote/                     # By an external provider
    └── forwarder/                  # HTTP forwarding and streaming
```
