# Configuration as code

Keep your queues, workflows and schedules in a `workly.yaml` next to your code, and deploy them with one command:

```sh
workly deploy
```

`workly deploy` compares the file with the server, shows what it will change, and creates and updates queues, workflows and schedules until the server matches. Running it again changes nothing, so it can run on every deploy of your app.

## Example

A nightly job that refreshes stock prices (see [task groups](groups.md) for the job itself) and a morning refresh of financial data:

```yaml
version: 1

queues:
  stock-prices:
    max_concurrency: 10
    rate_per_second: 2      # the price API allows 120 calls a minute
    max_attempts: 3
  financial-data:
    max_concurrency: 5
    timeout_seconds: 120

schedules:
  daily-stock-prices:
    cron: "0 22 * * 1-5"
    timezone: Europe/Stockholm
    url: ${API_URL}/jobs/start-price-update
    headers:
      Authorization: Bearer ${JOBS_TOKEN}

  refresh-financial-data:
    cron: "0 6 * * *"
    timezone: Europe/Stockholm
    url: ${API_URL}/jobs/refresh-financial-data
    payload:
      full: true
```

Check it, see the plan, deploy it:

```console
$ workly validate
workly.yaml is valid: 2 queues, 2 schedules.

$ workly plan
Plan for workly.yaml on https://api.workly.run:

  + create queue stock-prices
  ~ update queue financial-data
      max_concurrency: 3 → 5
      timeout_seconds: 30 → 120
  + create schedule daily-stock-prices
  ~ update schedule refresh-financial-data
      cron: 0 5 * * * → 0 6 * * *
      headers.Authorization: changed

2 to create, 2 to update, 0 unchanged.

$ workly deploy
…
Apply these changes to https://api.workly.run? [y/N] y

Created queue stock-prices
Updated queue financial-data
Created schedule daily-stock-prices
Updated schedule refresh-financial-data

Deployed workly.yaml: 2 created, 2 updated.
```

## Commands

| Command | |
|---|---|
| `workly validate` | Checks the file without contacting the server: field names and types, cron expressions, timezones, URLs, headers, and that every `${NAME}` is set. It runs the server's own validation, so a file that passes is one the server accepts. |
| `workly plan` | Shows what `deploy` would create, update and (with [`prune`](#pruning)) delete, setting by setting, and which `${NAME:-default}` values took their default. Changes nothing. |
| `workly deploy` | Shows the plan, asks, and applies it. `--yes` (`-y`) skips the question, as CI needs; without a terminal to ask on, it's required. |

All three read `workly.yaml` in the current directory, or the file given with `--file` (`-f`). `plan` and `deploy` connect like the other commands: `--url` or `WORKLY_URL`, and `--api-key` or `WORKLY_API_KEY`. They exit with a non-zero status on an invalid file or a failed change; a deploy that fails partway reports what it had applied, and running it again finishes the job.

## The file

| Key | |
|---|---|
| `version` | Required. `1`. |
| `prune` | `true` to delete what the file leaves out. See [Pruning](#pruning). Default `false`. |
| `queues` | Queue names to their settings. |
| `workflows` | Workflow names to their `steps` (a list) and `max_duration_seconds`. |
| `schedules` | Schedule names to their settings. |
| `x-…` | Ignored, so a key such as `x-defaults` can hold [anchors](#sharing-settings) for the rest of the file. |

Settings are the fields of the `PUT` requests in the [API](../api/openapi.yaml), with the same names, defaults and limits:

- **Queues:** `max_attempts`, `min_backoff_seconds`, `max_backoff_seconds`, `backoff_multiplier`, `timeout_seconds`, `retry_on_4xx`, `rate_per_second`, `max_concurrency` and `auto_pause` (`{after_failures: n}`, see [Auto-pause](concepts.md#auto-pause)).
- **Workflows:** `steps`, each with the settings in [Workflows](workflows.md#define-a-workflow), and `max_duration_seconds`.
- **Schedules:** `cron` and `url` or `workflow` (required), `timezone`, `method`, `headers`, `payload` or `body` and `content_type`, the retry settings, `overlap` and `missed` (see [Schedules](schedules.md)).

A `payload` can be any YAML, and is sent as JSON.

Settings work as `PUT` does: **a setting left out of the file gets its default**, not whatever it was before. The file describes each queue and schedule completely, so a change made in the dashboard to something the file declares is undone by the next deploy. To change it for good, change the file.

### Environment variables

`${NAME}` in a value is replaced with the environment variable `NAME`, so one file can serve several environments and keep secrets out of the repository. A variable that isn't set is an error, not an empty string. An unquoted value is read again after the replacement, so `max_concurrency: ${CONCURRENCY}` is a number.

`${NAME:-default}` uses `default` when `NAME` is unset or empty, as in the shell, so one file can work locally without exporting anything:

```yaml
url: ${API_URL:-http://localhost:8000}/jobs/nightly
```

`validate`, `plan` and `deploy` list every default they used, so a variable CI forgot to set shows up in the plan instead of quietly sending production schedules to `localhost`:

```console
Not set, so their defaults were used:
  API_URL: "http://localhost:8000" (schedules.daily-stock-prices.url, schedules.refresh-financial-data.url)
```

Keep secrets as plain `${NAME}`, without a default, so a missing one stops the deploy.

The plan never shows header values or bodies, only that they changed, since they often carry secrets.

### Sharing settings

YAML anchors (`&name`), aliases (`*name`) and merge keys (`<<`) work, so queues and schedules can share settings. Top-level keys starting with `x-` are ignored, which makes them a place to keep them:

```yaml
version: 1

x-price-api: &price-api
  max_concurrency: 2
  rate_per_second: 1        # one API key, shared by these queues

queues:
  stock-prices: *price-api
  earnings-dates:
    <<: *price-api
    max_attempts: 10        # keys given here win over merged ones
```

## Locally

`workly dev --config workly.yaml` applies the file each time the dev server starts, so a fresh database starts with your queues' limits and there's no separate deploy step. Restart it to apply changes. With `${NAME:-default}` in the URLs, the same file serves local and production.

## What deploying changes, and what it doesn't

- It **creates** queues, workflows and schedules the file declares that the server doesn't have, and **updates** those whose settings differ; one that already matches isn't touched, so its `updated_at` stays put. Workflows go before schedules, so a schedule can start one declared in the same file. A workflow run already going keeps the definition it started with.
- It **doesn't delete** anything unless the file sets [`prune: true`](#pruning). The plan lists the workflows and schedules on the server that aren't in the file, so you notice ones you meant to remove (`workly schedules rm NAME`, `workly workflows rm NAME`). Queues aren't listed: enqueueing creates them, so most have never been in a file.
- It **never pauses or resumes**. You pause during an incident, and a deploy shouldn't undo that: a paused queue or schedule stays paused, and the plan says so.
- A section left out of the file isn't managed by it: a file without `schedules` doesn't look at schedules at all. An empty one (`schedules: {}`) declares none, which only changes what the plan lists, or with `prune`, deletes every schedule.

### Pruning

With `prune: true` at the top of the file, each section it has is the whole truth: deploying also deletes the queues, workflows and schedules on the server that the section leaves out, whoever created them. The plan lists them:

```
Plan for workly.yaml on https://api.workly.run:

  - delete schedule old-report
  - delete workflow old-refresh
  - delete queue old-emails (and its 3 failed tasks)

0 to create, 0 to update, 3 to delete, 4 unchanged.
```

- A section left out of the file is still not managed: a file with `prune: true` but no `schedules` leaves every schedule alone.
- Deleting a schedule deletes its runs. Deleting a workflow keeps its runs, and those still going finish.
- Deleting a queue deletes its tasks, so a queue the file leaves out must have nothing left to deliver. If one has tasks pending, scheduled or running, the plan fails and names it, and nothing is deployed: add it under `queues`, or let its tasks finish (or `workly queues cancel-pending NAME`). Its failed tasks are deleted with it, and the plan says how many. Workly's own queues (`_workflows`, `_callbacks`) are never deleted.
- Since enqueueing creates a queue, every queue your app enqueues to must be in the file, or the next deploy fails while it has work and deletes it when it hasn't.
- Removed schedules are deleted before new schedules are created, so replacing a schedule works even when you're at a plan's schedule limit. Workflow and queue deletes happen after the creates and updates (workflows, then queues), so nothing left points at something gone.

In CI, `deploy --yes` deletes without asking, so a queue or schedule removed from the file in a pull request is gone once it merges. [Run `workly plan` on pull requests](#review-the-plan-in-pull-requests) so the deletes are part of the review.

## In CI

Deploy the file with your app using the official GitHub Action (`worklydev/workly`). It downloads a SHA-256 verified binary (cached across steps on Linux, macOS and Windows), adds `workly` to `PATH`, runs the plan and deploy, and writes a Markdown summary to the job page:

```yaml
- name: Deploy Workly configuration
  uses: worklydev/workly@v0
  with:
    api-key: ${{ secrets.WORKLY_API_KEY }}
  env:
    API_URL: https://api.example.com
    JOBS_TOKEN: ${{ secrets.JOBS_TOKEN }}
```

`url` defaults to `WORKLY_URL` if set, otherwise `https://api.workly.run`; set `url` to point at a self-hosted server. Pin to a major tag (`@v0`), an exact release (`@v0.5.2`, which installs the matching CLI version), or a commit SHA.

Run it once the app it calls is live: a new schedule or workflow step can be delivered as soon as it's deployed, and if its endpoint isn't out yet, those deliveries fail and retry. A step after your app's deploy step in the same job does this. If your host deploys on its own and reports the deployment to GitHub, as Vercel does, run it on the `deployment_status` event once the production deployment has succeeded:

```yaml
on: deployment_status

jobs:
  workly:
    if: github.event.deployment_status.state == 'success' && github.event.deployment.environment == 'Production'
    runs-on: ubuntu-latest
    permissions:
      contents: read
    steps:
      - uses: actions/checkout@v5   # the deployed commit
      - name: Deploy Workly configuration
        uses: worklydev/workly@v0
        with:
          api-key: ${{ secrets.WORKLY_API_KEY }}
```

The environment's name is whatever your host calls it (Vercel's is `Production`).

GitHub starts this workflow for every status the host reports. Railway, for example, reports `in_progress` and then `success`, so each deploy starts two runs: the first shows as skipped, and the one for `success` deploys.

### Review the plan in pull requests

With `command: plan`, the action runs `workly plan --format markdown --detailed-exitcode`, writes the plan to the job summary, and optionally posts or updates a single sticky comment on the pull request (`comment: changes` only comments when there are changes, and updates an existing comment back to "No changes" if they are reverted):

```yaml
on: pull_request

jobs:
  workly-plan:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      pull-requests: write
    steps:
      - uses: actions/checkout@v5
      - name: Plan Workly configuration
        uses: worklydev/workly@v0
        with:
          command: plan
          api-key: ${{ secrets.WORKLY_API_KEY }}
          comment: changes
          # fail-on-deletes: true   # uncomment to block PRs that delete queues, workflows or schedules
        env:
          API_URL: https://api.example.com
          JOBS_TOKEN: ${{ secrets.JOBS_TOKEN }}
```

Set `fail-on-deletes: true` to fail the check when a plan includes deletes (on `deploy`, this stops before applying any change). For fork pull requests without secrets, run `command: validate` instead: it checks `workly.yaml` offline without contacting the server.

### GitHub Action inputs and outputs

| Input | Default | Purpose |
|---|---|---|
| `command` | `deploy` | `deploy`, `plan`, `validate`, or `setup` (installs `workly` onto `PATH` for later steps). |
| `file` | `workly.yaml` | Path to the config file, relative to `working-directory`. |
| `working-directory` | `.` | Directory in which to run `workly`. |
| `url` | `https://api.workly.run` | Workly server URL (`WORKLY_URL` takes precedence over the default). |
| `api-key` | | Workly API key (defaults to `WORKLY_API_KEY`). Not needed for `validate` or `setup`. |
| `version` | action tag / `latest` | Explicit CLI release to install (e.g. `v0.5.2` or `latest`). |
| `fail-on-deletes` | `false` | Fail when the plan includes deletes (`prune: true`). |
| `summary` | `true` | Write the Markdown plan or result to `$GITHUB_STEP_SUMMARY`. |
| `comment` | `false` | Sticky PR comment mode for `plan`: `false`, `true`, `changes`, or `deletes`. |
| `github-token` | `github.token` | Token used for PR comments. |

Outputs: `version` (installed CLI version), `changed` (`true`/`false`), `has-deletes` (`true`/`false`), `exit-code` (`0` no changes, `2` changes, `3` changes with deletes), and `plan` (Markdown plan).

### Other CI systems

Outside GitHub Actions, install the pinned binary directly with `install.sh` (or `pip install workly-cli==0.5.1` in a Python project) and run `workly deploy --yes`:

```sh
WORKLY_VERSION=v0.5.1 curl -fsSL "https://raw.githubusercontent.com/worklydev/workly/v0.5.1/install.sh" | sh
workly deploy --yes
```

For environments that differ by more than a few values, keep a file per environment and pick one with `--file` (or the action's `file` input):

```sh
workly deploy --file workly.staging.yaml --yes
```
