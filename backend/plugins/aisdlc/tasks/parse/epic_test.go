/*
Licensed to the Apache Software Foundation (ASF) under one or more
contributor license agreements.  See the NOTICE file distributed with
this work for additional information regarding copyright ownership.
The ASF licenses this file to You under the Apache License, Version 2.0
(the "License"); you may not use this file except in compliance with
the License.  You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package parse

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const epicRunDir = "2026-12-03T21-07-27Z"

func epicFile(relative, body string) File {
	return File{Path: epicRunDir + "/" + relative, Body: body, BlobID: "blob-" + relative, CommitSHA: "commit"}
}

func epicSample() []File {
	return []File{
		epicFile("epic-tasks/RHAISTRAT-3149-E001.md", `---
epic_id: RHAISTRAT-3149-E001
parent_strat: RHAISTRAT-3149
title: Default genAiMcpRegistryServers for GA and verify delivered TP behaviour
jira_key: RHAI-138988
dependencies: []
ai_signals:
  open_questions: 1
---
## Description
Do not interpret this prose.
`),
		epicFile("epic-tasks/RHAISTRAT-3149-E002.md", `---
epic_id: RHAISTRAT-3149-E002
parent_strat: RHAISTRAT-3149
title: GA documentation for MLflow MCP Registry in Gen AI Studio
jira_key: RHAI-138989
dependencies:
  - RHAISTRAT-3149-E001
---
`),
		epicFile("epic-tasks/RHAISTRAT-3149-decomposition.md", `---
parent_strat: RHAISTRAT-3149
epic_count: 2
decompose_complete: true
---
## Epic List
`),
		epicFile("epic-reviews/RHAISTRAT-3149-decomp-review.md", `---
strat_id: RHAISTRAT-3149
score: 14
pass: true
recommendation: accept
issues: []
---
`),
		epicFile("decompose-runs/2026-12-03T21-07-27Z.yaml", `started: '2026-12-03T21:07:27Z'
completed: '2026-12-03T21:16:50Z'
batch_size: 50
total: 1
results:
- strat_id: RHAISTRAT-3149
  status: passed
  epic_count: 2
  score: 14
`),
	}
}

func TestSelectEpicPaths(t *testing.T) {
	entries := []TreeEntry{}
	for _, file := range epicSample() {
		entries = append(entries, TreeEntry{Path: file.Path, Type: "blob"})
	}
	entries = append(entries,
		TreeEntry{Path: epicRunDir + "/epic-tasks/RHAISTRAT-3149-E001-ai-signals.md", Type: "blob"},
		TreeEntry{Path: epicRunDir + "/strat-tasks/RHAISTRAT-3149.md", Type: "blob"},
		TreeEntry{Path: epicRunDir + "/decompose-runs/" + epicRunDir + "-report.html", Type: "blob"},
		TreeEntry{Path: epicRunDir + "/telemetry/raw/claude-otel.jsonl.gz", Type: "blob"},
		TreeEntry{Path: "current/epic-tasks/RHAISTRAT-3149-E001.md", Type: "blob"},
		TreeEntry{Path: epicRunDir + "/telemetry/usage.json", Type: "blob"},
		TreeEntry{Path: epicRunDir + "/epic-tasks/nested/RHAISTRAT-3149-E003.md", Type: "blob"},
	)
	require.Len(t, SelectPaths(ParserEpic, "", entries), 5)
	require.Len(t, SelectPaths(ParserEpic, "", entries, true), 6)
	require.Empty(t, SelectPaths(ParserEpic, "other", entries))
}

func TestParseEpicRunArtifacts(t *testing.T) {
	cfg := testConfig(ParserEpic)
	files := epicSample()
	// The YAML is deliberately last: associations must not depend on listing order.
	set := Parse(cfg, files)
	require.Empty(t, set.FileErrors)
	require.Len(t, set.Observations, 5)
	require.Len(t, set.Executions, 1)
	require.Len(t, set.WorkItems, 5) // one Strategy, two generated Epics, two Jira keys
	require.Equal(t, epicRunDir, set.Executions[0].SourceRunID)
	require.Equal(t, epicRunDir, set.Executions[0].BatchPath)
	require.Equal(t, "2026-12-03T21:07:27Z", set.Executions[0].StartedAtRaw)
	require.Equal(t, "2026-12-03T21:16:50Z", set.Executions[0].CompletedAtRaw)
	require.EqualValues(t, 563000, *set.Executions[0].DurationMs)
	require.Equal(t, 50, *set.Executions[0].BatchSize)
	require.Equal(t, 1, *set.Executions[0].Total)

	byPath := map[string]Observation{}
	for _, obs := range set.Observations {
		require.Len(t, obs.Evidence, 1)
		require.Contains(t, obs.Evidence[0].URI, "/-/blob/commit/")
		require.Equal(t, set.Executions[0].ID, obs.ExecutionID)
		byPath[obs.Path] = obs
	}
	epic := byPath[files[0].Path]
	require.Equal(t, "RHAISTRAT-3149-E001", epic.SubjectKey)
	require.Equal(t, []string{"source_work_item", "jira_issue"}, []string{epic.Links[0].Relation, epic.Links[1].Relation})
	var details map[string]any
	require.NoError(t, json.Unmarshal([]byte(epic.Extensions), &details))
	require.Equal(t, "RHAI-138988", details["jira_key"])
	require.Equal(t, "RHAISTRAT-3149", details["parent_strat"])
	require.Equal(t, "Default genAiMcpRegistryServers for GA and verify delivered TP behaviour", details["title"])
	require.NotContains(t, epic.Extensions, "Do not interpret")
	require.Equal(t, "RHAI-138989", findJiraKey(t, byPath[files[1].Path]))

	summary := byPath[files[2].Path]
	require.Equal(t, "complete", summary.RawResult)
	require.Contains(t, summary.Extensions, `"epic_count":2`)
	review := byPath[files[3].Path]
	require.Equal(t, KindAssessment, review.Kind)
	require.Equal(t, float64(14), *review.AssessmentTotal)
	require.Nil(t, review.AssessmentScale)
	require.Equal(t, "pass", review.RawVerdict)
	require.Contains(t, review.Extensions, `"recommendation":"accept"`)
	run := byPath[files[4].Path]
	require.Equal(t, "passed", run.RawResult)
	require.Len(t, run.Times, 2)
	require.Equal(t, "2026-12-03T21:07:27Z", run.Times[0].Raw)
	require.Equal(t, "2026-12-03T21:16:50Z", run.Times[1].Raw)
	require.Equal(t, "batch", run.Times[0].AppliesTo)
	require.Contains(t, run.Extensions, `"epic_count":2`)

	store := NewStore()
	store.Apply(set)
	store.Apply(Parse(cfg, files))
	require.Len(t, store.Observations, 5)
}

func TestParseEpicEmptyRunKeepsBatchTiming(t *testing.T) {
	file := epicFile("decompose-runs/"+epicRunDir+".yaml", `started: '2026-12-03T21:07:27Z'
completed: '2026-12-03T21:16:50Z'
batch_size: 50
total: 0
results: []
`)
	set := Parse(testConfig(ParserEpic), []File{file})
	require.Empty(t, set.FileErrors)
	require.Empty(t, set.Observations)
	require.Empty(t, set.WorkItems, "do not invent a Strategy for an empty batch")
	require.Len(t, set.Executions, 1)
	run := set.Executions[0]
	require.Equal(t, epicRunDir, run.SourceRunID)
	require.Equal(t, "2026-12-03T21:07:27Z", run.StartedAtRaw)
	require.Equal(t, "2026-12-03T21:16:50Z", run.CompletedAtRaw)
	require.Equal(t, time.Date(2026, 12, 3, 21, 7, 27, 0, time.UTC), *run.StartedAt)
	require.Equal(t, time.Date(2026, 12, 3, 21, 16, 50, 0, time.UTC), *run.CompletedAt)
	require.EqualValues(t, 563000, *run.DurationMs)
	require.Equal(t, 50, *run.BatchSize)
	require.Equal(t, 0, *run.Total)
}

func TestEpicRunCorrectionToEmptyKeepsCurrentBatchMetadata(t *testing.T) {
	files := epicSample()
	files[4].CollectedAt = time.Date(2026, 12, 3, 21, 17, 0, 0, time.UTC)
	corrected := files[4]
	corrected.BlobID = "corrected-empty-run"
	corrected.CollectedAt = corrected.CollectedAt.Add(time.Hour)
	corrected.Body = `started: '2026-12-03T21:07:27Z'
completed: '2026-12-03T21:20:00Z'
batch_size: 50
total: 0
results: []
`
	files = append(files, corrected)
	reversed := slices.Clone(files)
	slices.Reverse(reversed)
	for _, order := range [][]File{files, reversed} {
		set := Parse(testConfig(ParserEpic), order)
		require.Empty(t, set.FileErrors)
		require.Len(t, set.Observations, 5) // older item result remains as history
		require.Len(t, set.Executions, 1)
		require.Equal(t, "2026-12-03T21:20:00Z", set.Executions[0].CompletedAtRaw)
		require.Equal(t, 0, *set.Executions[0].Total)
		for _, obs := range set.Observations {
			if epicPath(obs.Path) != "run" {
				require.Empty(t, obs.ExecutionID)
			}
		}
	}
}

func findJiraKey(t *testing.T, obs Observation) string {
	t.Helper()
	var fields map[string]any
	require.NoError(t, json.Unmarshal([]byte(obs.Extensions), &fields))
	return fields["jira_key"].(string)
}

func TestEpicMissingJiraAndMalformedFiles(t *testing.T) {
	files := epicSample()
	files[0].Body = strings.Replace(files[0].Body, "RHAI-138988", "null", 1)
	files[1].Body = strings.Replace(files[1].Body, "RHAISTRAT-3149-E002", "RHAISTRAT-3149-E999", 1)
	set := Parse(testConfig(ParserEpic), files)
	require.Len(t, set.FileErrors, 1)
	require.Len(t, set.Observations, 4)
	require.Len(t, set.Observations[0].Links, 1)
	require.Equal(t, "jira_key", set.Observations[0].Unknowns[len(set.Observations[0].Unknowns)-1].Field)
}

func TestEpicMissingFieldsAndFailedResult(t *testing.T) {
	files := epicSample()
	files[0].Body = strings.Replace(files[0].Body, "jira_key: RHAI-138988\n", "", 1)
	files[2].Body = strings.Replace(files[2].Body, "decompose_complete: true", "decompose_complete: false", 1)
	files[3].Body = strings.Replace(files[3].Body, "score: 14\npass: true", "score: 0\npass: false", 1)
	files[4].Body = strings.Replace(files[4].Body, "status: passed", "status: failed", 1)
	set := Parse(testConfig(ParserEpic), files)
	require.Empty(t, set.FileErrors)
	require.Len(t, set.Observations, 5)
	require.Equal(t, "jira_key", set.Observations[0].Unknowns[len(set.Observations[0].Unknowns)-1].Field)
	require.Equal(t, "incomplete", set.Observations[2].RawResult)
	require.Equal(t, float64(0), *set.Observations[3].AssessmentTotal)
	require.Equal(t, "fail", set.Observations[3].RawVerdict)
	require.Equal(t, "failed", set.Observations[4].RawResult)
}

func TestEpicRunOnlyAssociatesListedStrategies(t *testing.T) {
	files := epicSample()
	files = append(files, epicFile("epic-tasks/RHAISTRAT-9999-E001.md", `---
epic_id: RHAISTRAT-9999-E001
parent_strat: RHAISTRAT-9999
title: Other Strategy
---
`))
	set := Parse(testConfig(ParserEpic), files)
	require.Empty(t, set.FileErrors)
	require.Len(t, set.Observations, 6)
	require.Empty(t, set.Observations[5].ExecutionID)
	require.NotEmpty(t, set.Observations[0].ExecutionID)
}

func TestEpicRunMembershipUsesLatestYAMLRevision(t *testing.T) {
	files := epicSample()
	oldRun := &files[4]
	oldRun.CollectedAt = time.Date(2026, 12, 3, 21, 17, 0, 0, time.UTC)
	newRun := *oldRun
	newRun.BlobID = "corrected-run-blob"
	newRun.CollectedAt = oldRun.CollectedAt.Add(time.Hour)
	newRun.Body = strings.ReplaceAll(oldRun.Body, "RHAISTRAT-3149", "RHAISTRAT-9999")
	files = append(files,
		epicFile("epic-tasks/RHAISTRAT-9999-E001.md", `---
epic_id: RHAISTRAT-9999-E001
parent_strat: RHAISTRAT-9999
title: Corrected Epic
---
`),
		epicFile("epic-tasks/RHAISTRAT-9999-decomposition.md", `---
parent_strat: RHAISTRAT-9999
epic_count: 2
decompose_complete: true
---
`),
		epicFile("epic-reviews/RHAISTRAT-9999-decomp-review.md", `---
strat_id: RHAISTRAT-9999
score: 14
pass: true
recommendation: accept
---
`),
		newRun,
	)
	check := func(files []File) map[string]string {
		t.Helper()
		set := Parse(testConfig(ParserEpic), files)
		require.Empty(t, set.FileErrors)
		require.Len(t, set.Observations, 9) // both run-YAML revisions remain as evidence
		require.Len(t, set.Executions, 1)
		membership := make(map[string]string)
		for _, obs := range set.Observations {
			membership[obs.ID] = obs.ExecutionID
			if epicPath(obs.Path) == "run" {
				continue // historical per-item run observations are retained
			}
			if strings.Contains(obs.Path, "RHAISTRAT-3149") {
				require.Empty(t, obs.ExecutionID, "older Strategy must not inherit the corrected run")
			} else {
				require.Equal(t, set.Executions[0].ID, obs.ExecutionID)
			}
		}
		return membership
	}
	forward := check(files)
	slices.Reverse(files)
	require.Equal(t, forward, check(files), "input order must not change batch membership")
	// Equal collection times have a stable blob-ID tie break rather than
	// depending on the database's row order.
	for i := range files {
		if files[i].BlobID == newRun.BlobID {
			files[i].CollectedAt = oldRun.CollectedAt
		}
	}
	require.Equal(t, forward, check(files))
	slices.Reverse(files)
	require.Equal(t, forward, check(files))
}

func TestEpicMalformedCurrentYAMLDoesNotReuseOldMembership(t *testing.T) {
	files := epicSample()
	files[4].CollectedAt = time.Date(2026, 12, 3, 21, 17, 0, 0, time.UTC)
	newRun := files[4]
	newRun.BlobID = "broken-revision"
	newRun.CollectedAt = newRun.CollectedAt.Add(time.Hour)
	newRun.Body = "started: ["
	files = append(files, newRun)
	reversed := slices.Clone(files)
	slices.Reverse(reversed)
	for _, order := range [][]File{files, reversed} {
		set := Parse(testConfig(ParserEpic), order)
		require.Len(t, set.FileErrors, 1)
		require.Len(t, set.Observations, 5) // valid historical YAML result survives
		for _, obs := range set.Observations {
			if epicPath(obs.Path) != "run" {
				require.Empty(t, obs.ExecutionID)
			}
		}
	}
}

func TestEpicInvalidYAMLAndRunTiming(t *testing.T) {
	files := epicSample()
	files[2].Body = "---\nepic_count: [\n---"
	files[4].Body = strings.Replace(files[4].Body, "21:16:50", "21:06:50", 1)
	set := Parse(testConfig(ParserEpic), files)
	require.Len(t, set.FileErrors, 2)
	require.Empty(t, set.Executions)
	require.Len(t, set.Observations, 3)
	for _, obs := range set.Observations {
		require.Empty(t, obs.ExecutionID)
	}
}
