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
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const autofixRun = "20260418-030819"

func autofixFixture() File {
	return File{
		Path:   autofixRun + "/auto-fix-runs/" + autofixRun + ".yaml",
		BlobID: "autofix-blob", CommitSHA: "autofix-commit",
		CollectedAt: time.Date(2026, 4, 18, 4, 0, 0, 0, time.UTC),
		Body: `run_id: 20260418-030819
started: '2026-04-18T03:08:19Z'
completed: '2026-04-18T03:41:12Z'
batch_size: 5
input_count: 3
results:
  passed: 1
  failed: 1
  split: 1
  errors: 0
  retried: 0
  retry_successes: 0
per_rfe:
- id: RHAIRFE-1889
  recommendation: submit
  auto_revised: false
  after_score: 9
- id: RFE-001
  tracker_ref: null
  role: intermediary
  recommendation: split
- id: RFE-002
  tracker_ref: RHAIRFE-1901
  recommendation: submit
  needs_attention: true
`,
	}
}

func TestSelectAutofixRunAndRFEUsageOnly(t *testing.T) {
	run := autofixFixture()
	paths := []string{
		run.Path, autofixRun + "/telemetry/usage.json",
		autofixRun + "/auto-fix-runs/issue-snapshot-" + autofixRun + ".yaml",
		autofixRun + "/rfe-reviews/RHAIRFE-1889-split-status.yaml",
		"initiative-rhaistrat/" + autofixRun + "/auto-fix-runs/" + autofixRun + ".yaml",
		"initiative-rhaistrat/" + autofixRun + "/telemetry/usage.json",
		"test-run/auto-fix-runs/test-run.yaml",
	}
	var entries []TreeEntry
	for _, p := range paths {
		entries = append(entries, TreeEntry{Path: p, Type: "blob"})
	}
	require.Equal(t, []TreeEntry{entries[0]}, SelectPaths(ParserAutofix, "", entries))
	require.Equal(t, []TreeEntry{entries[0], entries[1], entries[5]},
		SelectPaths(ParserAutofix, "", entries, true))
}

func TestSelectAutofixResultsAndUsageForSameRun(t *testing.T) {
	const run = "20261204-041502"
	entries := []TreeEntry{
		{Path: run + "/auto-fix-runs/" + run + ".yaml", Type: "blob"},
		{Path: run + "/telemetry/usage.json", Type: "blob"},
	}
	require.Equal(t, entries[:1], SelectPaths(ParserAutofix, "", entries))
	require.Equal(t, entries, SelectPaths(ParserAutofix, "", entries, true))
}

func TestParseAutofixReportKeepsAggregateAndLinksItems(t *testing.T) {
	cfg := testConfig(ParserAutofix)
	file := autofixFixture()
	set := Parse(cfg, []File{file})
	require.Empty(t, set.FileErrors)
	require.Len(t, set.Executions, 1)
	require.Len(t, set.Observations, 3)
	require.Len(t, set.WorkItems, 3)
	exec := set.Executions[0]
	require.Equal(t, autofixRun, exec.SourceRunID)
	require.Equal(t, 3, *exec.InputCount)
	require.Equal(t, 1, *exec.ResultsPassed)
	require.Equal(t, 1, *exec.ResultsFailed)
	require.Equal(t, 1, *exec.ResultsSplit)
	require.Equal(t, 0, *exec.ResultsErrors)
	require.Nil(t, exec.ResultsBlocked, "absent counts are unknown rather than zero")
	require.Equal(t, time.Date(2026, 4, 18, 3, 8, 19, 0, time.UTC), *exec.StartedAt)
	require.EqualValues(t, 1973000, *exec.DurationMs)
	require.Contains(t, exec.ReportURI, "/-/blob/autofix-commit/"+file.Path)
	require.Equal(t, file.BlobID, exec.ReportBlobID)
	require.Equal(t, "valid", exec.ReportValidationState)
	require.Equal(t, file.Path, exec.ReportFilePath)
	require.Equal(t, "RHAIRFE-1889", set.Observations[0].SubjectKey)
	require.Equal(t, "RFE-001", set.Observations[1].SubjectKey)
	require.Equal(t, "RHAIRFE-1901", set.Observations[2].SubjectKey)
	for _, item := range set.WorkItems {
		if item.ItemKey == "RFE-001" {
			require.Equal(t, "station", item.SourceSystem)
		}
	}
	for i, obs := range set.Observations {
		require.Equal(t, exec.ID, obs.ExecutionID)
		require.Equal(t, "/per_rfe/"+strconv.Itoa(i), obs.FieldSelector)
		require.Len(t, obs.Evidence, 1)
	}
}

func TestAutofixEmptyBatchAndCorrectedReport(t *testing.T) {
	file := autofixFixture()
	file.Body = `run_id: 20260418-030819
started: '2026-04-18T03:08:19Z'
completed: '2026-04-18T03:41:12Z'
input_count: 0
results: {passed: 0, failed: 0, errors: 0}
per_rfe: []
`
	cfg := testConfig(ParserAutofix)
	set := Parse(cfg, []File{file})
	require.Empty(t, set.FileErrors)
	require.Empty(t, set.Observations)
	require.Len(t, set.Executions, 1)
	require.Equal(t, 0, *set.Executions[0].InputCount)
	require.Equal(t, 0, *set.Executions[0].ResultsPassed)

	old := autofixFixture()
	newFile := file
	newFile.BlobID = "corrected-blob"
	newFile.CollectedAt = old.CollectedAt.Add(time.Hour)
	for _, files := range [][]File{{old, newFile}, {newFile, old}} {
		set = Parse(cfg, files)
		require.Empty(t, set.FileErrors)
		require.Len(t, set.Observations, 3, "historical item evidence is retained")
		require.Len(t, set.Executions, 1)
		require.Equal(t, newFile.BlobID, set.Executions[0].ReportBlobID)
		require.Equal(t, 0, *set.Executions[0].InputCount)
	}
}

func TestAutofixUnreadableCorrectionInvalidatesCurrentRun(t *testing.T) {
	a := autofixFixture()
	b := a
	b.BlobID = "unreadable-blob"
	b.CommitSHA = "new-commit"
	b.CollectedAt = a.CollectedAt.Add(time.Hour)
	b.Body = "run_id: ["
	c := b
	c.BlobID = "corrected-blob"
	c.CollectedAt = b.CollectedAt.Add(time.Hour)
	c.Body = strings.ReplaceAll(a.Body, "  failed: 1", "  failed: 0")
	cfg := testConfig(ParserAutofix)
	for _, files := range [][]File{{a, b}, {b, a}} {
		set := Parse(cfg, files)
		require.Len(t, set.FileErrors, 1)
		require.Len(t, set.CurrentFileErrors, 1)
		require.Len(t, set.Observations, 3, "keep historical item evidence")
		require.Len(t, set.Executions, 1)
		run := set.Executions[0]
		require.Equal(t, "invalid", run.ReportValidationState)
		require.Equal(t, b.BlobID, run.ReportBlobID)
		require.Contains(t, run.ReportURI, "/-/blob/new-commit/")
		require.Nil(t, run.ResultsPassed)
		require.Nil(t, run.ResultsFailed)
		require.Nil(t, run.StartedAt)
		for _, obs := range set.Observations {
			require.Equal(t, run.ID, obs.ExecutionID)
			require.NotEqual(t, run.ReportBlobID, obs.BlobID)
		}
	}
	set := Parse(cfg, []File{b, c, a})
	require.Len(t, set.Executions, 1)
	require.Equal(t, "valid", set.Executions[0].ReportValidationState)
	require.Equal(t, c.BlobID, set.Executions[0].ReportBlobID)
	require.Equal(t, 0, *set.Executions[0].ResultsFailed)
	require.Empty(t, set.CurrentFileErrors, "historical malformed revision must not block correction")
}

func TestAutofixProducerLocalIDsAreRunScoped(t *testing.T) {
	file := autofixFixture()
	set := Parse(testConfig(ParserAutofix), []File{file})
	other := file
	other.Path = "20260419-030819/auto-fix-runs/20260419-030819.yaml"
	other.Body = strings.ReplaceAll(file.Body, autofixRun, "20260419-030819")
	setOther := Parse(testConfig(ParserAutofix), []File{other})
	require.Empty(t, set.FileErrors)
	require.Empty(t, setOther.FileErrors)
	require.NotEqual(t, set.Observations[1].WorkItemID, setOther.Observations[1].WorkItemID)
	require.Equal(t, set.Observations[0].WorkItemID, setOther.Observations[0].WorkItemID,
		"confirmed Jira identity stays shared across runs")
}

func TestAutofixRejectsOtherReportStagesAndBadRunIDs(t *testing.T) {
	file := autofixFixture()
	original := file.Body
	file.Body = "type: rfe\nreport_stage: pre_submit\n" + original
	set := Parse(testConfig(ParserAutofix), []File{file})
	require.Empty(t, set.FileErrors)
	require.Equal(t, "pre_submit", set.Executions[0].ReportStage)
	for _, body := range []string{
		strings.Replace(original, "run_id: 20260418-030819", "run_id: other", 1),
		"type: initiative-rhaistrat\n" + original,
		"report_stage: unknown\n" + original,
		strings.Replace(original, "  failed: 1", "  failed: -1", 1),
	} {
		file.Body = body
		require.Len(t, Parse(testConfig(ParserAutofix), []File{file}).FileErrors, 1)
	}
}
