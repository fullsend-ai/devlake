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

package tasks

import (
	"strings"
	"testing"

	"github.com/apache/devlake/plugins/aisdlc/models"
	"github.com/apache/devlake/plugins/aisdlc/tasks/parse"
	"github.com/stretchr/testify/require"
)

func TestSelectIncrementalRuns(t *testing.T) {
	entries := []parse.TreeEntry{
		{Path: "RHAISTRAT/20261118-143311/pipeline-data.json"},
		{Path: "other/20261119-143311/telemetry/usage.json"},
		{Path: "RHAISTRAT/20261120-143311/strat-tasks/STRAT-1.md"},
		{Path: "RHAISTRAT/20261120-143311/telemetry/usage.json"},
	}
	seed, latest, err := selectIncrementalRuns(entries, "")
	require.NoError(t, err)
	require.Equal(t, "20261120-143311", latest)
	require.Equal(t, entries[2:], seed)

	next, latest, err := selectIncrementalRuns(entries, "20261119-143311")
	require.NoError(t, err)
	require.Equal(t, "20261120-143311", latest)
	require.Equal(t, entries[1:], next)

	// The last successful run is replayed even when it is the only run.
	retry, _, err := selectIncrementalRuns(entries[:2], "20261119-143311")
	require.NoError(t, err)
	require.Equal(t, entries[1:2], retry)

	empty, latest, err := selectIncrementalRuns(entries[:1], "20261120-143311")
	require.NoError(t, err)
	require.Empty(t, empty)
	require.Equal(t, "20261120-143311", latest)
}

func TestSelectIncrementalRunsRejectsUnstampedArtifacts(t *testing.T) {
	_, _, err := selectIncrementalRuns([]parse.TreeEntry{{Path: "run/telemetry/usage.json"}}, "")
	require.ErrorContains(t, err, "YYYY-MM-DDTHH-MM-SSZ")
	require.Empty(t, runID("run/20261399-143311/telemetry/usage.json"))
	require.Empty(t, runID("run/2026-13-26T21-08-19Z/telemetry/usage.json"))
	require.Equal(t, "20261118-143311", runID("initiative/20261118-143311/telemetry/usage.json"))
}

func TestSelectIncrementalEpicUTCRuns(t *testing.T) {
	entries := []parse.TreeEntry{
		{Path: "2026-11-25T21-08-19Z/telemetry/usage.json"},
		{Path: "2026-11-26T21-08-19Z/telemetry/usage.json"},
		{Path: "2026-11-27T01-02-03Z/telemetry/usage.json"},
	}
	seed, latest, err := selectIncrementalRuns(entries, "")
	require.NoError(t, err)
	require.Equal(t, "2026-11-27T01-02-03Z", latest)
	require.Equal(t, entries[2:], seed)

	next, latest, err := selectIncrementalRuns(entries, "2026-11-26T21-08-19Z")
	require.NoError(t, err)
	require.Equal(t, entries[1:], next)
	require.Equal(t, "2026-11-27T01-02-03Z", latest)
}

func TestSelectIncrementalTestPlanRuns(t *testing.T) {
	entries := []parse.TreeEntry{
		{Path: "RHAISTRAT/20261206-170900-RHAISTRAT-3142/feature/TestPlanReview.md"},
		{Path: "RHAISTRAT/20261207-200921-RHAISTRAT-3108/telemetry/usage.json"},
		{Path: "RHAISTRAT/20261207-200921-RHAISTRAT-3108/feature/TestPlan.md"},
	}
	seed, latest, err := selectIncrementalRuns(entries, "")
	require.NoError(t, err)
	require.Equal(t, "20261207-200921-RHAISTRAT-3108", latest)
	require.Equal(t, entries[1:], seed)
	require.Equal(t, testPlanRunLayout, runStyle(latest))
	require.True(t, selectedRunStyle(latest, models.RunStyleTimestamp))
	require.False(t, selectedRunStyle(latest, models.RunStyleJob))
	require.Empty(t, runID("RHAISTRAT/20261306-170900-RHAISTRAT-3142/feature/TestPlan.md"))
	next, _, err := selectIncrementalRuns(entries, "20261206-170900-RHAISTRAT-3142")
	require.NoError(t, err)
	require.Equal(t, entries, next)
}

func TestSelectIncrementalTestPlanMixedCompactRuns(t *testing.T) {
	entries := []parse.TreeEntry{
		{Path: "RHAISTRAT/20260519-110300/legacy/TestPlanReview.md"},
		{Path: "RHAISTRAT/20261206-170900-RHAISTRAT-3142/feature/TestPlanReview.md"},
		{Path: "RHAISTRAT/20261206-170900/legacy/TestPlan.md"},
		{Path: "RHAISTRAT/20261206-170900-RHAISTRAT-3142/telemetry/usage.json"},
	}
	seed, latest, err := selectIncrementalRuns(entries, "")
	require.NoError(t, err)
	require.Equal(t, "20261206-170900-RHAISTRAT-3142", latest)
	require.Equal(t, entries[1:], seed)

	next, latest, err := selectIncrementalRuns(entries, "20260519-110300")
	require.NoError(t, err)
	require.Equal(t, entries, next)
	require.Equal(t, "20261206-170900-RHAISTRAT-3142", latest)

	next, _, err = selectIncrementalRuns(entries, "20261206-170900")
	require.NoError(t, err)
	require.Equal(t, entries[1:], next)
	next, _, err = selectIncrementalRuns(entries, "20261206-170900-RHAISTRAT-3142")
	require.NoError(t, err)
	require.Equal(t, entries[1:], next)
}

func TestSelectIncrementalRejectsRunNamesTooLongForCheckpoint(t *testing.T) {
	prefix := "20261206-170900-RHAISTRAT-"
	maxRun := prefix + strings.Repeat("9", maxCheckpointRunLength-len(prefix))
	entries := []parse.TreeEntry{{Path: "RHAISTRAT/" + maxRun + "/feature/TestPlan.md"}}
	_, latest, err := selectIncrementalRuns(entries, "")
	require.NoError(t, err)
	require.Equal(t, maxRun, latest)

	entries = append(entries, parse.TreeEntry{Path: "RHAISTRAT/" + maxRun + "9/feature/TestPlan.md"})
	for _, watermark := range []string{"", maxRun} {
		_, _, err := selectIncrementalRuns(entries, watermark)
		require.ErrorContains(t, err, "exceeds the 64-character checkpoint limit")
		require.True(t, isRunLayoutError(err))
	}
}

func TestSelectIncrementalGitLabJobRuns(t *testing.T) {
	entries := []parse.TreeEntry{
		{Path: "RHAISTRAT/run-gitlab-job-9/pipeline-data.json"},
		{Path: "RHAISTRAT/run-gitlab-job-18443744771/pipeline-data.json"},
		{Path: "RHAISTRAT/run-gitlab-job-100/pipeline-data.json"},
	}
	seed, latest, err := selectIncrementalRuns(entries, "")
	require.NoError(t, err)
	require.Equal(t, "run-gitlab-job-18443744771", latest)
	require.Equal(t, entries[1:2], seed)

	next, _, err := selectIncrementalRuns(entries, "run-gitlab-job-100")
	require.NoError(t, err)
	require.Equal(t, []parse.TreeEntry{entries[1], entries[2]}, next)
}

func TestSelectIncrementalRejectsMixedRunStyles(t *testing.T) {
	_, _, err := selectIncrementalRuns([]parse.TreeEntry{
		{Path: "RHAISTRAT/20261118-143311/pipeline-data.json"},
		{Path: "RHAISTRAT/run-gitlab-job-18443744771/pipeline-data.json"},
	}, "")
	require.ErrorContains(t, err, "mixed run folder styles")
	_, _, err = selectIncrementalRuns([]parse.TreeEntry{
		{Path: "20261126-210819/telemetry/usage.json"},
		{Path: "2026-11-26T21-08-19Z/telemetry/usage.json"},
	}, "")
	require.ErrorContains(t, err, "mixed run folder styles")
}
