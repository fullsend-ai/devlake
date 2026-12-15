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
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/apache/devlake/plugins/aisdlc/models"
	"github.com/apache/devlake/plugins/aisdlc/tasks/parse"
	"github.com/stretchr/testify/require"
)

func TestListBlobsPaginatesAndFilters(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/user" {
			w.WriteHeader(http.StatusOK)
			return
		}
		if strings.Contains(r.URL.Path, "/repository/tree") && r.URL.Query().Get("ref") != "a1b2c3d4" {
			t.Errorf("tree ref = %q", r.URL.Query().Get("ref"))
		}
		if r.URL.Query().Get("page") == "1" {
			w.Header().Set("X-Next-Page", "2")
			_, _ = w.Write([]byte(`[
				{"id":"b1","path":"RHAIRFE/20260719-041307/RHAIRFE-1.result.md","type":"blob","mode":"100644"},
				{"id":"b2","path":"RHAIRFE/20260719-041307/scores.csv","type":"blob","mode":"100644"}
			]`))
			return
		}
		w.Header().Set("X-Next-Page", "")
		_, _ = w.Write([]byte(`[
			{"id":"b3","path":"RHAIRFE/current/RHAIRFE-2.result.md","type":"blob","mode":"120000"},
			{"id":"b4","path":"RHAIRFE/20261020-041115/RHAIRFE-2.result.md","type":"blob","mode":"100644"}
		]`))
	}))
	defer server.Close()

	client, err := NewGitlabClient(context.Background(), server.URL, "token")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := client.ListBlobs(context.Background(), "group/repo", "a1b2c3d4", "", parse.ParserRFE)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestUsageSelectionAndDownloadLimits(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/repository/tree"):
			_, _ = w.Write([]byte(`[
				{"id":"usage","path":"run/telemetry/usage.json","type":"blob","mode":"100644"},
				{"id":"raw","path":"run/telemetry/raw/claude-otel.jsonl.gz","type":"blob","mode":"100644"},
				{"id":"alias","path":"latest/telemetry/usage.json","type":"blob","mode":"100644"}
			]`))
		case strings.Contains(r.URL.Path, "large"):
			_, _ = w.Write([]byte(strings.Repeat("x", maxBodyBytes+1)))
		case strings.Contains(r.URL.Path, "missing"):
			http.NotFound(w, r)
		default:
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	defer server.Close()
	client := &GitlabClient{Base: server.URL, HTTP: server.Client(), Header: http.Header{}}
	entries, err := client.ListBlobs(context.Background(), "group/results", "sha", "", "", true)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "usage", entries[0].ID)
	_, err = client.GetRaw(context.Background(), "group/results", "sha", "large")
	require.ErrorContains(t, err, "exceeds")
	_, err = client.GetRaw(context.Background(), "group/results", "sha", "missing")
	require.ErrorContains(t, err, "404")
}

func TestListIncrementalGitLabJobRunsDoesNotEnterOlderFolders(t *testing.T) {
	var traversed []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Query().Get("path")
		traversed = append(traversed, path)
		switch path {
		case "RHAISTRAT":
			_, _ = w.Write([]byte(`[
				{"path":"RHAISTRAT/run-gitlab-job-9","type":"tree"},
				{"path":"RHAISTRAT/run-gitlab-job-18443744771","type":"tree"},
				{"path":"RHAISTRAT/run-gitlab-job-100","type":"tree"}
			]`))
		case "RHAISTRAT/run-gitlab-job-18443744771":
			_, _ = w.Write([]byte(`[{"id":"new","path":"RHAISTRAT/run-gitlab-job-18443744771/pipeline-data.json","type":"blob"}]`))
		case "RHAISTRAT/run-gitlab-job-100":
			_, _ = w.Write([]byte(`[{"id":"middle","path":"RHAISTRAT/run-gitlab-job-100/pipeline-data.json","type":"blob"}]`))
		default:
			t.Errorf("unexpected historical run traversal: %s", path)
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer server.Close()
	client := &GitlabClient{Base: server.URL, HTTP: server.Client(), Header: http.Header{}}

	entries, latest, err := client.ListIncrementalBlobs(context.Background(), "group/results", "sha", "RHAISTRAT", parse.ParserStrat, false, "", "")
	require.NoError(t, err)
	require.Equal(t, "run-gitlab-job-18443744771", latest)
	require.Len(t, entries, 1)
	require.Equal(t, "new", entries[0].ID)
	require.NotContains(t, traversed, "RHAISTRAT/run-gitlab-job-9")
	require.NotContains(t, traversed, "RHAISTRAT/run-gitlab-job-100")

	traversed = nil
	entries, latest, err = client.ListIncrementalBlobs(context.Background(), "group/results", "sha", "RHAISTRAT", parse.ParserStrat, false, "run-gitlab-job-100", "")
	require.NoError(t, err)
	require.Equal(t, "run-gitlab-job-18443744771", latest)
	require.Len(t, entries, 2)
	require.NotContains(t, traversed, "RHAISTRAT/run-gitlab-job-9")
}

func TestListIncrementalBlobsFiltersMixedRunStylesBeforeOrdering(t *testing.T) {
	var traversed []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Query().Get("path")
		traversed = append(traversed, path)
		switch path {
		case "RHAISTRAT":
			_, _ = w.Write([]byte(`[
				{"path":"RHAISTRAT/20261029-163129","type":"tree"},
				{"path":"RHAISTRAT/run-gitlab-job-9","type":"tree"},
				{"path":"RHAISTRAT/run-gitlab-job-10","type":"tree"}
			]`))
		case "RHAISTRAT/20261029-163129":
			_, _ = w.Write([]byte(`[{"id":"old","path":"RHAISTRAT/20261029-163129/pipeline-data.json","type":"blob"}]`))
		case "RHAISTRAT/run-gitlab-job-9":
			_, _ = w.Write([]byte(`[{"id":"job9","path":"RHAISTRAT/run-gitlab-job-9/pipeline-data.json","type":"blob"}]`))
		case "RHAISTRAT/run-gitlab-job-10":
			_, _ = w.Write([]byte(`[{"id":"job10","path":"RHAISTRAT/run-gitlab-job-10/pipeline-data.json","type":"blob"}]`))
		default:
			t.Errorf("unexpected tree traversal: %s", path)
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer server.Close()
	client := &GitlabClient{Base: server.URL, HTTP: server.Client(), Header: http.Header{}}
	list := func(watermark, style string) ([]parse.TreeEntry, string, error) {
		return client.ListIncrementalBlobs(context.Background(), "group/results", "sha", "RHAISTRAT", parse.ParserStrat, false, watermark, style)
	}

	_, _, err := list("", "")
	require.ErrorContains(t, err, "mixed run folder styles")
	require.Equal(t, []string{"RHAISTRAT"}, traversed, "auto must fail before descending into runs")

	traversed = nil
	entries, latest, err := list("", models.RunStyleJob)
	require.NoError(t, err)
	require.Equal(t, "run-gitlab-job-10", latest)
	require.Equal(t, "job10", entries[0].ID)
	require.Len(t, entries, 1)
	require.NotContains(t, traversed, "RHAISTRAT/20261029-163129")
	require.NotContains(t, traversed, "RHAISTRAT/run-gitlab-job-9")

	traversed = nil
	entries, latest, err = list("run-gitlab-job-9", models.RunStyleJob)
	require.NoError(t, err)
	require.Equal(t, "run-gitlab-job-10", latest)
	require.Len(t, entries, 2, "replay watermark run and collect newer numeric job ID")
	require.NotContains(t, traversed, "RHAISTRAT/20261029-163129")

	traversed = nil
	entries, latest, err = list("", models.RunStyleTimestamp)
	require.NoError(t, err)
	require.Equal(t, "20261029-163129", latest)
	require.Len(t, entries, 1)
	require.Equal(t, "old", entries[0].ID)
	require.NotContains(t, traversed, "RHAISTRAT/run-gitlab-job-9")
	require.NotContains(t, traversed, "RHAISTRAT/run-gitlab-job-10")
}

func TestListIncrementalBlobsWithoutRunDirectories(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("path") {
		case "RHAISTRAT":
			_, _ = w.Write([]byte(`[{"path":"RHAISTRAT/notes","type":"tree"}]`))
		case "RHAISTRAT/notes":
			_, _ = w.Write([]byte(`[{"id":"readme","path":"RHAISTRAT/notes/README.md","type":"blob"}]`))
		default:
			t.Errorf("unexpected traversal: %s", r.URL.RawQuery)
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer server.Close()
	client := &GitlabClient{Base: server.URL, HTTP: server.Client(), Header: http.Header{}}

	for _, watermark := range []string{"", "run-gitlab-job-100"} {
		entries, latest, err := client.ListIncrementalBlobs(context.Background(), "group/results", "sha", "RHAISTRAT", parse.ParserStrat, false, watermark, "")
		require.NoError(t, err)
		require.Empty(t, entries)
		require.Equal(t, watermark, latest)
	}
}

func TestListIncrementalEpicUTCRuns(t *testing.T) {
	var traversed []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Query().Get("path")
		traversed = append(traversed, path)
		switch path {
		case "epic":
			_, _ = w.Write([]byte(`[
				{"path":"epic/2026-11-25T21-08-19Z","type":"tree"},
				{"path":"epic/2026-11-26T21-08-19Z","type":"tree"}
			]`))
		case "epic/2026-11-26T21-08-19Z":
			_, _ = w.Write([]byte(`[{"id":"new","path":"epic/2026-11-26T21-08-19Z/telemetry/usage.json","type":"blob"}]`))
		default:
			t.Errorf("unexpected historical run traversal: %s", path)
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer server.Close()
	client := &GitlabClient{Base: server.URL, HTTP: server.Client(), Header: http.Header{}}

	entries, latest, err := client.ListIncrementalBlobs(context.Background(), "group/epic", "sha", "epic", "", true, "", "")
	require.NoError(t, err)
	require.Equal(t, "2026-11-26T21-08-19Z", latest)
	require.Len(t, entries, 1)
	require.Equal(t, "new", entries[0].ID)
	require.NotContains(t, traversed, "epic/2026-11-25T21-08-19Z")

	entries, latest, err = client.ListIncrementalBlobs(context.Background(), "group/epic", "sha", "epic", "", true, latest, "")
	require.NoError(t, err)
	require.Equal(t, "2026-11-26T21-08-19Z", latest)
	require.Len(t, entries, 1, "the watermark run is replayed on subsequent syncs")
}

func TestListIncrementalEpicArtifactsAtRepositoryRoot(t *testing.T) {
	var traversed []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dir := r.URL.Query().Get("path")
		traversed = append(traversed, dir)
		switch dir {
		case "":
			_, _ = w.Write([]byte(`[
				{"path":"2026-12-02T21-07-27Z","type":"tree"},
				{"path":"2026-12-03T21-07-27Z","type":"tree"}
			]`))
		case "2026-12-03T21-07-27Z":
			_, _ = w.Write([]byte(`[
				{"path":"2026-12-03T21-07-27Z/epic-tasks/RHAISTRAT-3149-E001.md","id":"epic","type":"blob"},
				{"path":"2026-12-03T21-07-27Z/epic-tasks/RHAISTRAT-3149-E001-ai-signals.md","id":"signals","type":"blob"},
				{"path":"2026-12-03T21-07-27Z/decompose-runs/2026-12-03T21-07-27Z.yaml","id":"run","type":"blob"},
				{"path":"2026-12-03T21-07-27Z/telemetry/usage.json","id":"usage","type":"blob"}
			]`))
		default:
			t.Errorf("unexpected historical run traversal: %s", dir)
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer server.Close()
	client := &GitlabClient{Base: server.URL, HTTP: server.Client(), Header: http.Header{}}

	entries, latest, err := client.ListIncrementalBlobs(context.Background(), "group/epic", "sha", "", parse.ParserEpic, true, "", "")
	require.NoError(t, err)
	require.Equal(t, "2026-12-03T21-07-27Z", latest)
	require.Len(t, entries, 3)
	require.NotContains(t, traversed, "2026-12-02T21-07-27Z")
	for _, entry := range entries {
		require.NotEqual(t, "signals", entry.ID)
	}
}

func TestListIncrementalTestPlanWithLegacyTimestampRun(t *testing.T) {
	var traversed []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dir := r.URL.Query().Get("path")
		traversed = append(traversed, dir)
		switch dir {
		case "RHAISTRAT":
			_, _ = w.Write([]byte(`[
				{"path":"RHAISTRAT/20260519-110300","type":"tree"},
				{"path":"RHAISTRAT/20261206-170900-RHAISTRAT-999","type":"tree"},
				{"path":"RHAISTRAT/20261206-170900-RHAISTRAT-1000","type":"tree"}
			]`))
		case "RHAISTRAT/20260519-110300":
			_, _ = w.Write([]byte(`[
				{"path":"RHAISTRAT/20260519-110300/legacy/TestPlanReview.md","id":"legacy","type":"blob"}
			]`))
		case "RHAISTRAT/20261206-170900-RHAISTRAT-999":
			_, _ = w.Write([]byte(`[
				{"path":"RHAISTRAT/20261206-170900-RHAISTRAT-999/feature/TestPlanReview.md","id":"review","type":"blob"},
				{"path":"RHAISTRAT/20261206-170900-RHAISTRAT-999/feature/TestPlan.md","id":"plan","type":"blob"},
				{"path":"RHAISTRAT/20261206-170900-RHAISTRAT-999/telemetry/usage.json","id":"usage","type":"blob"}
			]`))
		case "RHAISTRAT/20261206-170900-RHAISTRAT-1000":
			_, _ = w.Write([]byte(`[
				{"path":"RHAISTRAT/20261206-170900-RHAISTRAT-1000/feature/TestPlanReview.md","id":"same-second-review","type":"blob"}
			]`))
		default:
			t.Errorf("unexpected directory: %s", dir)
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer server.Close()
	client := &GitlabClient{Base: server.URL, HTTP: server.Client(), Header: http.Header{}}

	entries, latest, err := client.ListIncrementalBlobs(
		context.Background(), "group/test-plans", "sha", "RHAISTRAT", parse.ParserTestPlan, true, "", "",
	)
	require.NoError(t, err)
	require.Equal(t, "20261206-170900-RHAISTRAT-999", latest)
	require.Len(t, entries, 4)
	require.Equal(t, "same-second-review", entries[3].ID)
	require.NotContains(t, traversed, "RHAISTRAT/20260519-110300")

	replayed, replayCheckpoint, err := client.ListIncrementalBlobs(
		context.Background(), "group/test-plans", "sha", "RHAISTRAT", parse.ParserTestPlan, true, latest, "",
	)
	require.NoError(t, err)
	require.Equal(t, entries, replayed)
	require.Equal(t, latest, replayCheckpoint)
	require.NotContains(t, traversed, "RHAISTRAT/20260519-110300")

	entries, latest, err = client.ListIncrementalBlobs(
		context.Background(), "group/test-plans", "sha", "RHAISTRAT", parse.ParserTestPlan, true, "20260519-110300", "",
	)
	require.NoError(t, err)
	require.Equal(t, "20261206-170900-RHAISTRAT-999", latest)
	require.Len(t, entries, 5)
}

func TestListIncrementalAutofixRetainsInitiativeUsage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("path") {
		case "":
			_, _ = w.Write([]byte(`[
				{"path":"20261120-041537","type":"tree"},
				{"path":"initiative-rhaistrat","type":"tree"}
			]`))
		case "initiative-rhaistrat":
			_, _ = w.Write([]byte(`[{"path":"initiative-rhaistrat/20261124-080819","type":"tree"}]`))
		case "initiative-rhaistrat/20261124-080819":
			_, _ = w.Write([]byte(`[{"id":"initiative","path":"initiative-rhaistrat/20261124-080819/telemetry/usage.json","type":"blob"}]`))
		case "20261120-041537":
			_, _ = w.Write([]byte(`[
				{"id":"rfe","path":"20261120-041537/auto-fix-runs/20261120-041537.yaml","type":"blob"},
				{"id":"usage","path":"20261120-041537/telemetry/usage.json","type":"blob"}
			]`))
		default:
			t.Errorf("unexpected directory: %s", r.URL.String())
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer server.Close()
	client := &GitlabClient{Base: server.URL, HTTP: server.Client(), Header: http.Header{}}
	entries, latest, err := client.ListIncrementalBlobs(
		context.Background(), "group/autofix", "sha", "", parse.ParserAutofix, true, "", "",
	)
	require.NoError(t, err)
	require.Equal(t, "20261124-080819", latest)
	require.Len(t, entries, 1)
	require.Equal(t, "initiative", entries[0].ID)

	entries, latest, err = client.ListIncrementalBlobs(
		context.Background(), "group/autofix", "sha", "", parse.ParserAutofix, true, "20261120-041537", "",
	)
	require.NoError(t, err)
	require.Equal(t, "20261124-080819", latest)
	require.Len(t, entries, 3)
}

func TestNewGitlabClientFallsBackToPrivateToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("PRIVATE-TOKEN") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	client, err := NewGitlabClient(context.Background(), server.URL, "private")
	if err != nil {
		t.Fatal(err)
	}
	if client.Header.Get("PRIVATE-TOKEN") != "private" {
		t.Fatalf("header = %v", client.Header)
	}
}

func TestListIncrementalBlobsAcceptsDottedParentDirectory(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("path") {
		case "results.v2":
			_, _ = w.Write([]byte(`[{"path":"results.v2/run-gitlab-job-100","type":"tree"}]`))
		case "results.v2/run-gitlab-job-100":
			_, _ = w.Write([]byte(`[{"id":"new","path":"results.v2/run-gitlab-job-100/pipeline-data.json","type":"blob"}]`))
		default:
			t.Errorf("unexpected request: %s", r.URL.String())
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer server.Close()
	client := &GitlabClient{Base: server.URL, HTTP: server.Client(), Header: http.Header{}}

	entries, latest, err := client.ListIncrementalBlobs(context.Background(), "group/results", "sha", "results.v2", parse.ParserStrat, false, "", "")
	require.NoError(t, err)
	require.Equal(t, "run-gitlab-job-100", latest)
	require.Len(t, entries, 1)
}

func TestListIncrementalBlobsRejectsFilePrefix(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/repository/files/") {
			_, _ = w.Write([]byte(`{"file_path":"results/pipeline-data.json","blob_id":"file"}`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer server.Close()
	client := &GitlabClient{Base: server.URL, HTTP: server.Client(), Header: http.Header{}}

	_, _, err := client.ListIncrementalBlobs(context.Background(), "group/results", "sha", "results/pipeline-data.json", parse.ParserStrat, false, "", "")
	require.Error(t, err)
	require.True(t, isRunLayoutError(err))
}
