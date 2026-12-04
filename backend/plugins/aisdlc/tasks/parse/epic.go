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

type epicTask struct {
	EpicID      string `yaml:"epic_id"`
	ParentStrat string `yaml:"parent_strat"`
	JiraKey     string `yaml:"jira_key"`
	Title       string `yaml:"title"`
}

type epicDecomposition struct {
	ParentStrat       string `yaml:"parent_strat"`
	EpicCount         *int   `yaml:"epic_count"`
	DecomposeComplete *bool  `yaml:"decompose_complete"`
}

type epicReview struct {
	StratID        string   `yaml:"strat_id"`
	Score          *float64 `yaml:"score"`
	Pass           *bool    `yaml:"pass"`
	Recommendation string   `yaml:"recommendation"`
}

type epicRun struct {
	Started   string `yaml:"started"`
	Completed string `yaml:"completed"`
	BatchSize *int   `yaml:"batch_size"`
	Total     *int   `yaml:"total"`
	Results   []struct {
		StratID   string   `yaml:"strat_id"`
		Status    string   `yaml:"status"`
		EpicCount *int     `yaml:"epic_count"`
		Score     *float64 `yaml:"score"`
	} `yaml:"results"`
}

func parseEpicArtifact(cfg Config, file File) (built, error) {
	switch epicPath(file.Path) {
	case "epic":
		return parseEpicTask(cfg, file)
	case "decomposition":
		return parseEpicDecomposition(cfg, file)
	case "review":
		return parseEpicReview(cfg, file)
	case "run":
		return parseEpicRun(cfg, file)
	default:
		return built{}, fmt.Errorf("unsupported Epic artifact %s", file.Path)
	}
}

// Only YAML front matter is interpreted. The prose remains available through
// the collected raw file and the revision-pinned GitLab evidence URI.
func epicFrontMatter(body string, dest any) error {
	body = strings.TrimPrefix(body, "\ufeff")
	lines := strings.Split(body, "\n")
	if len(lines) < 3 || strings.TrimSpace(lines[0]) != "---" {
		return fmt.Errorf("missing YAML front matter")
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			return yaml.Unmarshal([]byte(strings.Join(lines[1:i], "\n")), dest)
		}
	}
	return fmt.Errorf("unterminated YAML front matter")
}

func epicStrategy(id string) (WorkItem, error) {
	if !jiraKeyPattern.MatchString(id) {
		return WorkItem{}, fmt.Errorf("invalid Strategy ID %q", id)
	}
	return jiraWorkItem(id, "strategy"), nil
}

func epicObservation(cfg Config, file File, kind, selector string, subject WorkItem) Observation {
	id := ObservationID(cfg.SourceID, file.BlobID, file.Path, selector, kind)
	obs := baseObservation(cfg, file, id, kind, subject, "", "git-epic-v0.1", "structured_artifact", selector)
	obs.Evidence = []Evidence{evidence(cfg, file, id, selector)}
	obs.Unknowns = standardUnknowns(id, false)
	return obs
}

func epicExtensions(obs *Observation, fields any) error {
	raw, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	obs.Extensions = string(raw)
	return nil
}

func parseEpicTask(cfg Config, file File) (built, error) {
	var task epicTask
	if err := epicFrontMatter(file.Body, &task); err != nil {
		return built{}, fmt.Errorf("Epic task: %w", err)
	}
	if task.EpicID+".md" != path.Base(file.Path) || !epicTaskName.MatchString(path.Base(file.Path)) ||
		task.Title == "" {
		return built{}, fmt.Errorf("Epic task has missing title or mismatched epic_id")
	}
	parent, err := epicStrategy(task.ParentStrat)
	if err != nil || !strings.HasPrefix(task.EpicID, task.ParentStrat+"-E") {
		return built{}, fmt.Errorf("Epic task has invalid parent_strat: %q", task.ParentStrat)
	}
	// The generated ID is the Epic identity, even when a Jira key is assigned
	// later. Jira is an evidenced link, not a replacement for the source ID.
	epic := WorkItem{
		ID:             ID(cfg.SourceID, "epic", task.EpicID),
		SourceSystem:   "station",
		SourceInstance: cfg.SourceID,
		EntityKind:     "epic",
		ItemKey:        task.EpicID,
		IdStatus:       IdStatusSourceID,
		MatchStatus:    MatchUnresolved,
	}
	obs := epicObservation(cfg, file, KindProcessing, "frontmatter", epic)
	if err := epicExtensions(&obs, map[string]any{
		"epic_id": task.EpicID, "parent_strat": task.ParentStrat, "title": task.Title, "jira_key": task.JiraKey,
	}); err != nil {
		return built{}, err
	}
	obs.Links = append(obs.Links, Link{
		ID: ID(obs.ID, "link", parent.ID), ObservationID: obs.ID, Role: "input",
		Relation: "source_work_item", WorkItemID: parent.ID, EvidenceStatus: "recorded",
	})
	items := []WorkItem{epic, parent}
	if task.JiraKey != "" {
		if !jiraKeyPattern.MatchString(task.JiraKey) {
			return built{}, fmt.Errorf("Epic task has invalid jira_key %q", task.JiraKey)
		}
		jira := jiraWorkItem(task.JiraKey, "epic")
		items = append(items, jira)
		obs.Links = append(obs.Links, Link{
			ID: ID(obs.ID, "link", jira.ID), ObservationID: obs.ID, Role: "output",
			Relation: "jira_issue", WorkItemID: jira.ID, EvidenceStatus: "recorded",
		})
	} else {
		obs.Unknowns = append(obs.Unknowns, unknown(obs.ID, "jira_key", "Epic has no Jira key", "a Jira key in the Epic task front matter"))
	}
	return built{observations: []Observation{obs}, workItems: items}, nil
}

func parseEpicDecomposition(cfg Config, file File) (built, error) {
	var doc epicDecomposition
	if err := epicFrontMatter(file.Body, &doc); err != nil {
		return built{}, fmt.Errorf("decomposition: %w", err)
	}
	subject, err := epicStrategy(doc.ParentStrat)
	if err != nil {
		return built{}, err
	}
	if path.Base(file.Path) != doc.ParentStrat+"-decomposition.md" || doc.EpicCount == nil ||
		*doc.EpicCount < 0 || doc.DecomposeComplete == nil {
		return built{}, fmt.Errorf("decomposition has mismatched parent_strat or missing/invalid count or completion")
	}
	obs := epicObservation(cfg, file, KindProcessing, "frontmatter", subject)
	if *doc.DecomposeComplete {
		obs.RawResult = "complete"
	} else {
		obs.RawResult = "incomplete"
	}
	if err := epicExtensions(&obs, map[string]any{
		"parent_strat": doc.ParentStrat, "epic_count": *doc.EpicCount, "decompose_complete": *doc.DecomposeComplete,
	}); err != nil {
		return built{}, err
	}
	return built{observations: []Observation{obs}, workItems: []WorkItem{subject}}, nil
}

func parseEpicReview(cfg Config, file File) (built, error) {
	var doc epicReview
	if err := epicFrontMatter(file.Body, &doc); err != nil {
		return built{}, fmt.Errorf("decomposition review: %w", err)
	}
	subject, err := epicStrategy(doc.StratID)
	if err != nil {
		return built{}, err
	}
	if path.Base(file.Path) != doc.StratID+"-decomp-review.md" || doc.Score == nil || doc.Pass == nil ||
		doc.Recommendation == "" {
		return built{}, fmt.Errorf("review has mismatched strat_id or missing score, pass, or recommendation")
	}
	obs := epicObservation(cfg, file, KindAssessment, "frontmatter", subject)
	obs.AssessmentTotal = doc.Score // The front matter does not specify a score scale.
	if *doc.Pass {
		obs.RawVerdict = "pass"
	} else {
		obs.RawVerdict = "fail"
	}
	if err := epicExtensions(&obs, map[string]any{
		"strat_id": doc.StratID, "score": *doc.Score, "pass": *doc.Pass, "recommendation": doc.Recommendation,
	}); err != nil {
		return built{}, err
	}
	return built{observations: []Observation{obs}, workItems: []WorkItem{subject}}, nil
}

func parseEpicRun(cfg Config, file File) (built, error) {
	var doc epicRun
	if err := yaml.Unmarshal([]byte(file.Body), &doc); err != nil {
		return built{}, fmt.Errorf("decompose run: %w", err)
	}
	// The run file identifies a batch, not an attempt or a per-item result.
	runDir := path.Dir(path.Dir(file.Path))
	runID := path.Base(runDir)
	if path.Base(file.Path) != runID+".yaml" {
		return built{}, fmt.Errorf("decompose run filename differs from run directory")
	}
	started, err := time.Parse(time.RFC3339Nano, doc.Started)
	if err != nil {
		return built{}, fmt.Errorf("invalid run started: %w", err)
	}
	completed, err := time.Parse(time.RFC3339Nano, doc.Completed)
	if err != nil || completed.Before(started) {
		return built{}, fmt.Errorf("invalid run completed or completed before started")
	}
	if (doc.BatchSize != nil && *doc.BatchSize < 0) || (doc.Total != nil && *doc.Total < 0) {
		return built{}, fmt.Errorf("invalid run batch_size or total")
	}
	startedUTC, completedUTC := started.UTC(), completed.UTC()
	durationMs := completed.UnixMilli() - started.UnixMilli()
	exec := Execution{
		ID: ID(cfg.SourceID, "execution", runDir), SourceID: cfg.SourceID, StationID: cfg.StationID,
		SourceRunID: runID, RunIDType: "batch_folder", PipelineIDStatus: "unknown", BatchPath: runDir,
		StartedAtRaw: doc.Started, CompletedAtRaw: doc.Completed,
		StartedAt: &startedUTC, CompletedAt: &completedUTC, DurationMs: &durationMs,
		BatchSize: doc.BatchSize, Total: doc.Total,
	}
	result := built{execution: &exec}
	seen := map[string]bool{}
	for _, item := range doc.Results {
		subject, err := epicStrategy(item.StratID)
		if err != nil {
			return built{}, err
		}
		if seen[item.StratID] || item.Status == "" || item.EpicCount == nil || *item.EpicCount < 0 {
			return built{}, fmt.Errorf("duplicate or incomplete run result for %s", item.StratID)
		}
		seen[item.StratID] = true
		selector := "/results/" + item.StratID
		obs := epicObservation(cfg, file, KindProcessing, selector, subject)
		obs.ExecutionID = exec.ID
		obs.Unknowns = standardUnknowns(obs.ID, true)
		obs.RawResult = item.Status // This is the item result, not a batch-level status.
		obs.Times = []TimeEntry{ClassifyTime(doc.Started), ClassifyTime(doc.Completed)}
		obs.Times[0].Type, obs.Times[0].AppliesTo = "run_started", "batch"
		obs.Times[1].Type, obs.Times[1].AppliesTo = "run_completed", "batch"
		if err := epicExtensions(&obs, map[string]any{
			"strat_id": item.StratID, "status": item.Status, "epic_count": *item.EpicCount,
			"score": item.Score, "batch_size": doc.BatchSize, "total": doc.Total,
		}); err != nil {
			return built{}, err
		}
		result.observations = append(result.observations, obs)
		result.workItems = append(result.workItems, subject)
	}
	return result, nil
}
