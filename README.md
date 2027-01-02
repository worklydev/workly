# Workly

[![Release](https://img.shields.io/github/v/release/worklydev/workly?label=release)](https://github.com/worklydev/workly/releases/latest)
[![PyPI](https://img.shields.io/pypi/v/workly?label=PyPI&logo=pypi&logoColor=white)](https://pypi.org/project/workly/)
[![npm](https://img.shields.io/npm/v/%40worklydev%2Fsdk?label=npm&logo=npm)](https://www.npmjs.com/package/@worklydev/sdk)
[![Docker image](https://img.shields.io/badge/image-ghcr.io%2Fworklydev%2Fworkly-blue?logo=docker&logoColor=white)](https://github.com/worklydev/workly/pkgs/container/workly)
[![Docs](https://img.shields.io/badge/docs-workly.run-orange)](https://workly.run/docs/)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

**The open-source Cloud Tasks.** Your app enqueues a task with a URL, and Workly delivers it as a signed HTTP request, retrying with backoff until your endpoint answers 2xx. Every attempt is kept with its status, error and response body. Run it locally, as a pod in your cluster, or hosted at [workly.run](https://workly.run).

Next to queues, schedules call an endpoint on a cron timetable, with the same retries, signing and history: cron for HTTP endpoints, separate from queues.

> **Beta:** Workly is in beta. Until 1.0.0, a release may include breaking changes.

## Install

```sh
pip install "workly[cli]"   # the Python SDK plus the workly binary
# or just the binary:
curl -fsSL https://raw.githubusercontent.com/worklydev/workly/main/install.sh | sh
```

Binaries for Linux, macOS and Windows are also on the [releases page](https://github.com/worklydev/workly/releases).

With Docker (the image runs `workly serve` by default; `dev` needs no configuration):

```sh
docker run -p 7337:7337 ghcr.io/worklydev/workly dev
docker run -p 7337:7337 -e WORKLY_DATABASE_URL=postgres://... -e WORKLY_SIGNING_SECRET=... ghcr.io/worklydev/workly
```

## Try it

```sh
workly dev    # from a checkout: just dev
```

The dashboard is at http://localhost:7337.

Enqueue a task to the built-in echo target, which fails half the time:

```sh
curl -X POST localhost:7337/v1/queues/demo/tasks \
  -d '{"url": "http://localhost:7337/_dev/echo?fail_rate=0.5", "payload": {"hello": "world"}}'
```

Then follow its retries and final state in the dashboard, or:

```sh
curl localhost:7337/v1/tasks/<id>
curl localhost:7337/v1/tasks/<id>/attempts
```

Queues are created on first use. Configure them to limit how fast they deliver, then pause, resume or cancel their pending tasks:

```sh
curl -X PUT localhost:7337/v1/queues/demo -d '{"rate_per_second": 5, "max_concurrency": 2}'
curl -X POST localhost:7337/v1/queues/demo/pause
```

From Python, with the [SDK](sdks/python) (`pip install workly`):

```python
from workly import Workly

task = Workly().tasks.enqueue("demo", url="http://localhost:7337/_dev/echo", payload={"hello": "world"})
```

From TypeScript, with the [SDK](sdks/typescript) (`npm install @worklydev/sdk`):

```ts
import { Workly } from '@worklydev/sdk';

const task = await new Workly().tasks.enqueue('demo', { url: 'http://localhost:7337/_dev/echo', payload: { hello: 'world' } });
```

Call an endpoint on a cron timetable with a [schedule](docs/schedules.md). Each call is a run, retried and recorded like a task:

```sh
curl -X PUT localhost:7337/v1/schedules/nightly -d '{"cron": "0 3 * * *", "timezone": "Europe/Stockholm", "url": "http://localhost:7337/_dev/echo"}'
curl -X POST localhost:7337/v1/schedules/nightly/trigger   # run it now
```

Fan out with a [task group](docs/groups.md): enqueue tasks into a group, close it, and Workly enqueues one callback, with how they went, once they've all finished:

```python
from workly import Callback, Workly

workly = Workly()
group = workly.groups.create(name="daily-stock-prices", on_complete=Callback(url="https://api.example.com/jobs/refresh-views"))
for company in companies:
    workly.tasks.enqueue("stock-prices", url="https://api.example.com/jobs/update-stock-price", payload={"symbol": company.symbol}, group_id=group.id)
workly.groups.close(group.id)
```

From your coding agent, over [MCP](docs/mcp.md): every server serves `/mcp`, so an agent can enqueue test tasks, see why deliveries fail and retry them once the handler is fixed. For Claude Code (Codex, Cursor and VS Code are in [the MCP docs](docs/mcp.md#connect)):

```sh
claude mcp add --transport http workly-dev http://localhost:7337/mcp
```

For hosted Workly, the Workly plugin adds the MCP server along with skills for debugging failed deliveries and for adding Workly to an app ([Codex too](docs/mcp.md#plugin-for-claude-code-and-codex)). In Claude Code:

```
/plugin install workly --marketplace worklydev/workly
```

Or with the CLI:

```sh
workly tasks enqueue demo "http://localhost:7337/_dev/echo?fail_rate=0.5" -d '{"hello": "world"}'
workly tasks get <id>
workly queues ls
workly queues failures demo       # the queue's failed tasks, grouped by error
workly queues retry-failed demo   # after an outage: replay the queue's failed tasks
workly schedules ls               # schedules with their next and last run
workly runs ls --schedule nightly # a schedule's runs, newest first
workly groups ls                  # task groups with their progress
```

Keep queues, workflows and schedules in a `workly.yaml` and deploy them with your app ([configuration as code](docs/deploy.md)):

```sh
workly plan                       # what would change
workly deploy --yes               # create and update until the server matches the file
```

Or in GitHub Actions (downloads a SHA-256 verified binary, writes a job summary, and can post sticky PR plan comments):

```yaml
- uses: worklydev/workly@v0
  with:
    api-key: ${{ secrets.WORKLY_API_KEY }}
```

Prometheus metrics are at `/metrics` (see [docs/metrics.md](docs/metrics.md)).

To run Workly in production with Postgres, on Docker, Compose or Kubernetes, see [docs/self-hosting.md](docs/self-hosting.md). Every setting is in [docs/configuration.md](docs/configuration.md).

Deliveries are signed with `Workly-Signature` (HMAC-SHA256 of `"<Workly-Timestamp>.<body>"`). In `workly dev` the secret is `workly-dev-secret`.

## Development

Requires Go 1.27+, Node 22+ (for the dashboard and the TypeScript SDK), [uv](https://docs.astral.sh/uv/) (for the Python SDK), [just](https://github.com/casey/just) and Docker (for Postgres tests).

```sh
just dev        # run a local server at http://localhost:7337
just build      # build bin/workly with the dashboard embedded
just dashboard-dev  # dashboard with hot reload on :5173, against `just dev`
just docs       # docs site with hot reload on :4321, from docs/
just test       # run tests
just test-all   # run tests against SQLite and Postgres
just loadtest   # load test a running server (see docs/performance.md)
just release-snapshot  # build release binaries and PyPI wheels locally
```

See [AGENTS.md](AGENTS.md) for repo conventions.

## Contributing

Issues and pull requests are welcome; see [CONTRIBUTING.md](CONTRIBUTING.md). Commits need a DCO sign-off (`git commit -s`). Report security problems privately, as in [SECURITY.md](SECURITY.md).

## License

Workly, its dashboard and its SDKs are licensed under the [Apache License 2.0](LICENSE).
