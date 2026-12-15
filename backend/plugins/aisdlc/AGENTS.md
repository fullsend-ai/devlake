# aisdlc Plugin — Agent Context

Data-source plugin that collects AISDLC station artifacts from GitLab repositories and stores shared observations. Result parsers cover RFE Creator (`rfe-assess-data`), RFE Autofixer (`rfe-autofixer-results`), Strategy Creator (`strat-pipeline-data`), Epic Decomposer (`epic-decomposer-results`), and Test Plans (`test-plans-data`).

See [README.md](README.md) for supported data, UI/API configuration, error handling,
storage, and queries. `agentic-telemetry/v1` usage summaries are supported across
RFE, Epic, and Strategy results repositories.

## Build & Test

```bash
cd backend
go test ./plugins/aisdlc/... -v
golangci-lint run ./plugins/aisdlc/...
```

Single-file verification: `go vet ./plugins/aisdlc/...`

## Layout

- `impl/impl.go` — plugin interfaces
- `models/` — connection, scope, scope config, observations, and `migrationscripts/register.go`
- `tasks/` — `collectFiles` → `extractObservations` → `extractUsage` / `linkWorkItems` → `checkDownloads`
- `tasks/parse/` — pure parsers and identity rules
- `tasks/testdata/` — small RFE and Strategy source fixtures; Epic source-shaped fixtures live in parser tests
- `api/` — connections, scopes, scope configs, remote scopes, blueprints

## History mode

Results repositories keep timestamped or job-named batch directories on the branch tip. Collect that tree. Do not walk git history.

`RHAIRFE/current` and `RHAISTRAT/current` are symlinks to the latest batch. Skip any path segment named `current` or `latest` so the batch is stored once, under its timestamp directory.

Opt-in `collectionMode: incremental` seeds from the newest selected `YYYYMMDD-HHMMSS`, `YYYYMMDD-HHMMSS-<Strategy key>` (Test Plans), `YYYY-MM-DDTHH-MM-SSZ` (Epic Decomposer), or `run-gitlab-job-<number>` run folder (the latter compares numeric GitLab job IDs). Compact timestamps with and without Strategy keys are selected together, including all folders at the watermark's `YYYYMMDD-HHMMSS` timestamp. The full folder name breaks ties when choosing the watermark. Other mixed formats in one scope are rejected by default; `runStyle: job` ignores timestamp folders and `runStyle: timestamp` ignores job folders before ordering. Epic UTC timestamps still cannot be ordered against compact timestamps. Changing the run style re-seeds the checkpoint. The checkpoint watermark advances in `checkDownloads` only after extraction succeeds and no selected downloads failed. It lists parent directories at the branch tip without descending into historical run folders; it never walks commit history. Backdated/older-ID runs require a full-tree backfill.

Observation identity is `source_id + blob sha + path + field selector + observation_kind`. A later commit that does not change the blob updates `collected_at` and does not add a row. `collected_at` is the time `collectFiles` last saw the blob in the tree. Extraction copies that time, so a raw file that has left the tree keeps its previous stamp.

## Field mapping

Configured on the scope, never inferred from the repo name: `tenant_id`, `source_id`, `station_id`, `parser` (`rfe_assess`, `rfe_autofixer`, `strat_pipeline`, `epic_decomposer`, or `test_plan`).

`usageMode: "summary"` adds `<run>/telemetry/usage.json` independently of the
result parser. An empty parser is allowed only with summary ingestion enabled.
Empty/`off` usage mode preserves existing result-only scopes. Raw telemetry
files are not fetched.

Usage reports are versioned by source/path/blob. `usage_runs` selects current
report revisions; queries must join through it and exclude `conflicted` rows.
Unknown measurements stay NULL; cost is decimal, counts are int64. Parsing is
field-wise and logs producer errors without failing valid siblings or files.
Only known schema versions are interpreted. Database failures remain fatal.
The final `checkDownloads` subtask marks all-download, all-result-download, or all-summary-download failures as failed only after valid files are processed. Checkpoint diagnostics are byte-bounded.

`rfe_assess` reads `*.result.md` only. `scores.csv` repeats those totals and is ignored. Each file is one `assessment` observation for the Jira RFE key in the filename. The batch folder is a timestamp with an unspecified timezone, not a CI execution, so no execution row is created. Attempt, pipeline id, and consumed revision stay unknown.

`rfe_autofixer` reads only timestamped RFE `auto-fix-runs/<run>.yaml`, not `issue-snapshot-*.yaml`, split-status files, or `initiative-rhaistrat` reports. Usage selection remains independent: when `usageMode: summary` and the prefix is the repository root, both root-level RFE and nested Initiative summaries stay collected. The YAML `run_id` must match its batch folder. Its aggregate `results` counters, input count, source timestamps, and revision-pinned report URI live on the execution; no success/failed/partial outcome is inferred. Each `per_rfe[]` entry is a processing observation associated with the execution and its source-file selector. `tracker_ref` is the Jira identity when present; older RHAIRFE IDs can also identify a Jira issue. Unresolved producer-local `RFE-xxx` IDs remain station work items, never fabricated Jira issues. Report corrections retain historical observations, while the execution's counts/URI come from the latest collected report revision.
If the newest Autofixer YAML revision is unreadable, upsert a provenance-only `invalid` execution with its blob and report URI and NULL counts/times, preserving historical per-RFE observations but never marking them current. Queries for current results must require `report_validation_state = 'valid'` and `observation.blob_id = execution.report_blob_id`. Incremental checkpoint `result_parse_failures` blocks advancement only for selected current reports at or above the run watermark; historical invalid revisions do not block progress.

`strat_pipeline` reads `pipeline-data.json` when the batch has one. Each `strategies[]` entry is one `processing_result` observation. A score on that entry stays on the same observation. `source_rfe` is an input link (`source_work_item`), not a causal handoff. The file's `timestamp` identifies a batch execution whose id is the batch folder. `run_id: "artifacts"` is not unique and is not used as the execution id. Pipeline id and attempt stay unknown. Timezone-free timestamps are not normalized.

Batches with no `pipeline-data.json` use `strat-tasks/*.md` front matter. Those files do not identify a run, so they do not create an execution. `jira_key: null` leaves the subject unconfirmed.

`epic_decomposer` selects Epic tasks (`epic-tasks/*-E*.md`, excluding `*-ai-signals.md`), decomposition summaries, decomposition reviews, and `decompose-runs/*.yaml` under run folders. Only YAML front matter is interpreted in Markdown files; prose stays in the raw file and GitLab evidence link. A generated Epic stays a station work item, linked as an output to a separate Jira work item if its Jira key is present. The parent Strategy is an input link. The YAML supplies an execution and per-Strategy processing results; started/completed times apply to the batch, not to each Strategy. The review score is not assigned a scale from the Markdown body.
The execution stores source run timestamps, normalized times, duration, batch size, and total even when `results: []` produces no Strategy observations. The execution timing columns are introduced by `20261204000001_add_execution_timing.go`; do not invent a Strategy to preserve empty-batch metadata.
Retain observations from all run-YAML blob revisions, but use only the latest `collected_at` revision per run-YAML path to associate Epic, decomposition, and review observations with that execution. Break equal-timestamp ties by blob ID; an unreadable latest revision must not restore older membership. Raw-row query order is not authoritative.

`test_plan` selects only `<run>/<feature>/TestPlanReview.md` and `TestPlan.md` in timestamp-Strategy runs (one older timestamp-only run also exists). Front matter `source_key` identifies the Strategy (reject a disagreement when the run folder names a Strategy); review score, pass and verdict are stored on an assessment (pass in extensions), and the plan URI is stored on a separate processing observation and evidence. Both observations share an execution identified by the run directory; usage selection is independent and its current report is joined by the exact `batch_path + "/telemetry/usage.json"` under the same source/project/connection. Do not attribute the usage report's CI timing to a single feature or attempt.

Other `summary.json`, originals, HTML reports, and raw `claude-otel.jsonl.gz` are not collected.

## Conventions

- Connection stores `gitlab_connection_id` only. The token is read from `_tool_gitlab_connections`.
- Do not import `plugins/gitlab`.
- Do not insert `issues` or `issue_relationships`. `linkWorkItems` sets `domain_issue_id` only when `issues.issue_key` matches exactly one row.
- Project-scoped tool rows set `_raw_data_params` from the scope (`connectionId` and `fullName`) so deleting a scope removes them. Work items are shared by the connection and stay unstamped.
- Apache 2.0 license header on every new `.go` file.

## Don'ts

- Don't add a model to `GetTablesInfo()` without a migration script.
- Don't treat a folder name as an attempt.
- Don't convert a date-only value to midnight UTC.
- Don't store GitLab credentials on the aisdlc connection.
