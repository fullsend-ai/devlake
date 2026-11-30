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
	"testing"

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
	require.ErrorContains(t, err, "YYYYMMDD-HHMMSS or run-gitlab-job-<number>")
	require.Empty(t, runID("run/20261399-143311/telemetry/usage.json"))
	require.Equal(t, "20261118-143311", runID("initiative/20261118-143311/telemetry/usage.json"))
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
	require.ErrorContains(t, err, "mixed timestamp and GitLab job")
}
