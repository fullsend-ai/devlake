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
	"path"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const testPlanDir = "RHAISTRAT/20261206-170900-RHAISTRAT-3142/intelligent_inference_scheduling_for_llm_d_on_gke"

func TestTestPlanSelection(t *testing.T) {
	run := path.Dir(testPlanDir)
	entries := []TreeEntry{
		{Path: testPlanDir + "/TestPlanReview.md", Type: "blob"},
		{Path: testPlanDir + "/TestPlan.md", Type: "blob"},
		{Path: run + "/telemetry/usage.json", Type: "blob"},
		{Path: testPlanDir + "/TestPlanGaps.md", Type: "blob"},
		{Path: testPlanDir + "/README.md", Type: "blob"},
		{Path: testPlanDir + "/test_cases/TestPlan.md", Type: "blob"},
		{Path: "RHAISTRAT/current/feature/TestPlan.md", Type: "blob"},
		{Path: testPlanDir + "/TestPlan.md", Type: "blob", Mode: "120000"},
	}
	require.Equal(t, entries[:2], SelectPaths(ParserTestPlan, "RHAISTRAT", entries))
	require.Equal(t, entries[:3], SelectPaths(ParserTestPlan, "RHAISTRAT", entries, true))
	require.Empty(t, SelectPaths(ParserTestPlan, "other", entries, true))
	require.True(t, Matches(ParserTestPlan, "RHAISTRAT/20260519-110300/legacy/TestPlanReview.md"))
}

func TestTestPlanReviewPlanAndUsageIdentity(t *testing.T) {
	cfg := testConfig(ParserTestPlan)
	cfg.ProjectPath = "redhat/rhel-ai/agentic-ci/test-plans-data"
	files := []File{
		{
			Path: testPlanDir + "/TestPlanReview.md", BlobID: "review", CommitSHA: "commit",
			Body: "---\nfeature: intelligent_inference_scheduling_for_llm_d_on_gke\nsource_key: RHAISTRAT-3142\nscore: 9\npass: true\nverdict: Ready\n---\n# Review\n",
		},
		{
			Path: testPlanDir + "/TestPlan.md", BlobID: "plan", CommitSHA: "commit",
			Body: "---\nfeature: intelligent_inference_scheduling_for_llm_d_on_gke\nsource_key: RHAISTRAT-3142\nstatus: Draft\n---\n# Plan\n",
		},
	}
	set := Parse(cfg, files)
	require.Empty(t, set.FileErrors)
	require.Len(t, set.Executions, 1)
	require.Len(t, set.WorkItems, 1)
	require.Len(t, set.Observations, 2)
	exec := set.Executions[0]
	require.Equal(t, path.Dir(testPlanDir), exec.BatchPath)
	require.Equal(t, "20261206-170900-RHAISTRAT-3142", exec.SourceRunID)
	require.Equal(t, "unknown", exec.PipelineIDStatus) // CI identity comes from usage, not the folder.
	for _, obs := range set.Observations {
		require.Equal(t, exec.ID, obs.ExecutionID)
		require.Equal(t, "RHAISTRAT-3142", obs.SubjectKey)
		require.Len(t, obs.Evidence, 1)
		require.Contains(t, obs.Evidence[0].URI, "/-/blob/commit/"+obs.Path)
	}
	review, plan := set.Observations[0], set.Observations[1]
	require.Equal(t, KindAssessment, review.Kind)
	require.Equal(t, float64(9), *review.AssessmentTotal)
	require.Nil(t, review.AssessmentScale)
	require.Equal(t, "Ready", review.RawVerdict)
	var reviewFields map[string]any
	require.NoError(t, json.Unmarshal([]byte(review.Extensions), &reviewFields))
	require.Equal(t, true, reviewFields["pass"])
	require.Equal(t, KindProcessing, plan.Kind)
	require.Equal(t, "Draft", plan.RawResult)
	var planFields map[string]any
	require.NoError(t, json.Unmarshal([]byte(plan.Extensions), &planFields))
	require.Equal(t, plan.Evidence[0].URI, planFields["plan_uri"])

	usage := ParseUsage(cfg, File{
		Path: path.Dir(testPlanDir) + "/telemetry/usage.json", BlobID: "usage",
		Body: `{"schema":"agentic-telemetry/v1","pipeline":"test-plan-generator","run_id":"20261206-170900-RHAISTRAT-3142","source":"fullsend-metrics","ci":{"project":"redhat/rhel-ai/agentic-ci/test-plan-generator","pipeline_id":"3160904212","job_id":"18695223152","job_name":"fullsend-generate-test-plans","job_url":"https://gitlab.com/redhat/rhel-ai/agentic-ci/test-plan-generator/-/jobs/18695223152"},"totals":{"cost_usd":14.265529,"input_tokens":1773,"output_tokens":145867,"cache_read_tokens":15540729,"cache_creation_tokens":533259,"reasoning_tokens":33984,"api_requests":null,"tool_calls":229,"turns":204,"user_prompts":null},"by_model":{},"started_at":"2026-12-06T17:09:01.195Z","finished_at":"2026-12-06T17:59:55.208Z","raw":{}}`,
	})
	require.Equal(t, "valid", usage.ValidationState)
	require.Equal(t, exec.BatchPath, path.Dir(path.Dir(usage.Path)))
	require.Equal(t, exec.SourceRunID, usage.SourceRunID)
	require.Equal(t, "3160904212", usage.CIPipelineID)
	require.Equal(t, "18695223152", usage.CIJobID)
	require.NotNil(t, usage.DurationMs)
	require.Equal(t, int64(3054013), *usage.DurationMs)
	require.Equal(t, "14.265529", *usage.Totals.CostUSD)
}

func TestTestPlanDoesNotConflateRunsOrInventKeys(t *testing.T) {
	cfg := testConfig(ParserTestPlan)
	file := File{Path: testPlanDir + "/TestPlanReview.md", BlobID: "first", CollectedAt: time.Now(),
		Body: "---\nsource_key: RHAISTRAT-3142\nscore: 0\npass: false\nverdict: Revise\n---\n"}
	first := Parse(cfg, []File{file})
	require.Empty(t, first.FileErrors)
	require.Equal(t, "Revise", first.Observations[0].RawVerdict)
	require.Contains(t, first.Observations[0].Extensions, `"pass":false`)
	file.BlobID = "second"
	second := Parse(cfg, []File{file})
	require.NotEqual(t, first.Observations[0].ID, second.Observations[0].ID)
	require.Equal(t, first.Executions[0].ID, second.Executions[0].ID)
	file.Path = "RHAISTRAT/20261207-170900-RHAISTRAT-3142/other/TestPlanReview.md"
	other := Parse(cfg, []File{file})
	require.NotEqual(t, first.Executions[0].ID, other.Executions[0].ID)
	file.Body = "---\nsource_key: RHAISTRAT-9999\nscore: 9\npass: true\nverdict: Ready\n---\n"
	require.Len(t, Parse(cfg, []File{file}).FileErrors, 1)
	file.Body = "---\nsource_key: null\nscore: 9\npass: true\nverdict: Ready\n---\n"
	require.Len(t, Parse(cfg, []File{file}).FileErrors, 1)
	file.Body = "---\nsource_key: RHAISTRAT-3142\nscore: 9\npass: null\nverdict: Ready\n---\n"
	require.Len(t, Parse(cfg, []File{file}).FileErrors, 1)
}

func TestTestPlanRejectsOverlongMetadataWithoutDroppingValidFiles(t *testing.T) {
	cfg := testConfig(ParserTestPlan)
	valid := File{
		Path: testPlanDir + "/TestPlan.md", BlobID: "valid",
		Body: "---\nsource_key: RHAISTRAT-3142\nstatus: " + strings.Repeat("é", 255) + "\n---\n",
	}
	const legacyDir = "RHAISTRAT/20260519-110300/legacy/"
	for _, tt := range []struct {
		name, filename, frontMatter, wantError string
	}{
		{"key", "TestPlan.md", "source_key: RHAISTRAT-" + strings.Repeat("9", 246), "source_key exceeds 255 characters"},
		{"status", "TestPlan.md", "source_key: RHAISTRAT-1\nstatus: " + strings.Repeat("é", 256), "status exceeds 255 characters"},
		{"verdict", "TestPlanReview.md", "source_key: RHAISTRAT-1\nscore: 9\npass: true\nverdict: " + strings.Repeat("é", 65), "verdict exceeds 64 characters"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bad := File{Path: legacyDir + tt.filename, BlobID: "bad", Body: "---\n" + tt.frontMatter + "\n---\n"}
			set := Parse(cfg, []File{bad, valid})
			require.Len(t, set.FileErrors, 1)
			require.Contains(t, set.FileErrors[0], tt.wantError)
			require.Len(t, set.Observations, 1)
			require.Equal(t, valid.Path, set.Observations[0].Path)
		})
	}
}
