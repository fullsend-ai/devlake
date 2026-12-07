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
	"fmt"
	"path"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type autofixCounts struct {
	Passed         *int `yaml:"passed"`
	Failed         *int `yaml:"failed"`
	Split          *int `yaml:"split"`
	Blocked        *int `yaml:"blocked"`
	Reclassify     *int `yaml:"reclassify"`
	Errors         *int `yaml:"errors"`
	Retried        *int `yaml:"retried"`
	RetrySuccesses *int `yaml:"retry_successes"`
}

type autofixRFE struct {
	ID             string   `yaml:"id"`
	TrackerRef     string   `yaml:"tracker_ref"`
	Role           string   `yaml:"role"`
	Recommendation string   `yaml:"recommendation"`
	AutoRevised    *bool    `yaml:"auto_revised"`
	NeedsAttention *bool    `yaml:"needs_attention"`
	BeforeScore    *float64 `yaml:"before_score"`
	AfterScore     *float64 `yaml:"after_score"`
	RevisionCycles *int     `yaml:"revision_cycles"`
}

type autofixReport struct {
	Type        string         `yaml:"type"`
	ReportStage string         `yaml:"report_stage"`
	RunID       string         `yaml:"run_id"`
	Started     string         `yaml:"started"`
	Completed   string         `yaml:"completed"`
	BatchSize   *int           `yaml:"batch_size"`
	InputCount  *int           `yaml:"input_count"`
	Results     *autofixCounts `yaml:"results"`
	PerRFE      []autofixRFE   `yaml:"per_rfe"`
}

func parseAutofixRun(cfg Config, file File) (built, error) {
	var doc autofixReport
	if err := yaml.Unmarshal([]byte(file.Body), &doc); err != nil {
		return built{}, fmt.Errorf("Autofixer report: %w", err)
	}
	runDir := path.Dir(path.Dir(file.Path))
	runID := path.Base(runDir)
	if doc.RunID != runID || doc.Type != "" && doc.Type != "rfe" ||
		doc.ReportStage != "" && doc.ReportStage != "final" && doc.ReportStage != "pre_submit" ||
		doc.Results == nil {
		return built{}, fmt.Errorf("Autofixer report has mismatched run_id, unsupported type or stage, or no results")
	}
	started, err := time.Parse(time.RFC3339Nano, doc.Started)
	if err != nil {
		return built{}, fmt.Errorf("invalid Autofixer started: %w", err)
	}
	completed, err := time.Parse(time.RFC3339Nano, doc.Completed)
	if err != nil || completed.Before(started) {
		return built{}, fmt.Errorf("invalid Autofixer completed or completed before started")
	}
	for name, count := range map[string]*int{
		"input_count": doc.InputCount, "batch_size": doc.BatchSize,
		"passed": doc.Results.Passed, "failed": doc.Results.Failed,
		"split": doc.Results.Split, "blocked": doc.Results.Blocked,
		"reclassify": doc.Results.Reclassify, "errors": doc.Results.Errors,
		"retried": doc.Results.Retried, "retry_successes": doc.Results.RetrySuccesses,
	} {
		if count != nil && *count < 0 {
			return built{}, fmt.Errorf("negative Autofixer %s", name)
		}
	}
	startedUTC, completedUTC := started.UTC(), completed.UTC()
	duration := completed.UnixMilli() - started.UnixMilli()
	exec := Execution{
		ID: ID(cfg.SourceID, "execution", runDir), SourceID: cfg.SourceID, StationID: cfg.StationID,
		SourceRunID: doc.RunID, RunIDType: "batch_folder", PipelineIDStatus: "unknown",
		BatchPath: runDir, StartedAtRaw: doc.Started, CompletedAtRaw: doc.Completed,
		StartedAt: &startedUTC, CompletedAt: &completedUTC, DurationMs: &duration,
		BatchSize: doc.BatchSize, InputCount: doc.InputCount,
		ResultsPassed: doc.Results.Passed, ResultsFailed: doc.Results.Failed,
		ResultsSplit: doc.Results.Split, ResultsBlocked: doc.Results.Blocked,
		ResultsReclassify: doc.Results.Reclassify, ResultsErrors: doc.Results.Errors,
		ResultsRetried: doc.Results.Retried, ResultsRetrySuccesses: doc.Results.RetrySuccesses,
		ReportURI: blobURI(cfg, file), ReportFilePath: file.Path, ReportBlobID: file.BlobID,
		ReportStage: doc.ReportStage, ReportValidationState: "valid",
	}
	result := built{execution: &exec}
	for i, item := range doc.PerRFE {
		if item.ID == "" {
			return built{}, fmt.Errorf("Autofixer per_rfe[%d] has no id", i)
		}
		// tracker_ref is authoritative in newer reports. Older reports only
		// identify the Jira issue by id. RFE-001 with no tracker_ref is a
		// producer-local identifier, not a confirmed Jira issue.
		var subject WorkItem
		switch {
		case jiraKeyPattern.MatchString(item.TrackerRef):
			subject = jiraWorkItem(item.TrackerRef, "rfe")
		case item.TrackerRef != "":
			return built{}, fmt.Errorf("Autofixer per_rfe[%d] has invalid tracker_ref", i)
		case strings.HasPrefix(item.ID, "RHAIRFE-") && jiraKeyPattern.MatchString(item.ID):
			subject = jiraWorkItem(item.ID, "rfe")
		default:
			subject = WorkItem{
				ID: ID(cfg.SourceID, runDir, "autofix-rfe", item.ID), SourceSystem: "station",
				SourceInstance: cfg.SourceID, EntityKind: "rfe", ItemKey: item.ID,
				IdStatus: IdStatusUnconfirmed, MatchStatus: MatchUnresolved,
			}
		}
		selector := fmt.Sprintf("/per_rfe/%d", i)
		obsID := ObservationID(cfg.SourceID, file.BlobID, file.Path, selector, KindProcessing)
		obs := baseObservation(cfg, file, obsID, KindProcessing, subject, exec.ID, "git-autofix-v0.1", "reported_run_item", selector)
		// Recommendation is an item-level recommendation, not a run outcome.
		obs.RawResult = item.Recommendation
		ext, err := json.Marshal(map[string]any{
			"id": item.ID, "tracker_ref": item.TrackerRef, "role": item.Role,
			"recommendation": item.Recommendation, "auto_revised": item.AutoRevised,
			"needs_attention": item.NeedsAttention, "before_score": item.BeforeScore,
			"after_score": item.AfterScore, "revision_cycles": item.RevisionCycles,
		})
		if err != nil {
			return built{}, err
		}
		obs.Extensions = string(ext)
		obs.Evidence = []Evidence{evidence(cfg, file, obsID, selector)}
		obs.Unknowns = standardUnknowns(obsID, true)
		result.observations = append(result.observations, obs)
		result.workItems = append(result.workItems, subject)
	}
	return result, nil
}

// A current unreadable report still has a known path and blob revision. Upsert
// this provenance-only execution to clear any counts from the prior revision.
// Historical per-RFE observations stay available, but their blob IDs do not
// match the current report and must not be shown as current.
func invalidAutofixExecution(cfg Config, file File) Execution {
	runDir := path.Dir(path.Dir(file.Path))
	return Execution{
		ID: ID(cfg.SourceID, "execution", runDir), SourceID: cfg.SourceID, StationID: cfg.StationID,
		SourceRunID: path.Base(runDir), RunIDType: "batch_folder", PipelineIDStatus: "unknown",
		BatchPath: runDir, ReportURI: blobURI(cfg, file), ReportFilePath: file.Path,
		ReportBlobID: file.BlobID, ReportValidationState: "invalid",
	}
}
