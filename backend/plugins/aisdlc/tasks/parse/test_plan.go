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
	"math"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

type testPlanFrontMatter struct {
	SourceKey string   `yaml:"source_key"`
	Feature   string   `yaml:"feature"`
	Status    string   `yaml:"status"`
	Score     *float64 `yaml:"score"`
	Pass      *bool    `yaml:"pass"`
	Verdict   string   `yaml:"verdict"`
}

var testPlanRunKey = regexp.MustCompile(`(?:^|-)([A-Z][A-Z0-9]+-\d+)$`)
var testPlanFolder = regexp.MustCompile(`^\d{8}-\d{6}-[A-Z][A-Z0-9]+-\d+$`)

// Both artifacts identify the same Strategy, but neither supplies an attempt
// identifier. Their common run directory identifies only the producer batch.
func parseTestPlanArtifact(cfg Config, file File) (built, error) {
	var doc testPlanFrontMatter
	if err := parseYAMLFrontMatter(file.Body, &doc); err != nil {
		return built{}, fmt.Errorf("test plan: %w", err)
	}
	if !jiraKeyPattern.MatchString(doc.SourceKey) {
		return built{}, fmt.Errorf("test plan has no valid source_key")
	}
	if len(doc.SourceKey) > 255 { // Jira keys contain only ASCII characters.
		return built{}, fmt.Errorf("test plan source_key exceeds 255 characters")
	}
	runDir := path.Dir(path.Dir(file.Path))
	if runDir == "." || runDir == "/" || path.Base(runDir) == "." {
		return built{}, fmt.Errorf("test plan has no run directory")
	}
	// When the run folder names its Strategy, a disagreeing front matter
	// must not silently attach this artifact to the wrong run.
	if match := testPlanRunKey.FindStringSubmatch(path.Base(runDir)); match != nil && match[1] != doc.SourceKey {
		return built{}, fmt.Errorf("test plan source_key differs from run directory")
	}
	subject := jiraWorkItem(doc.SourceKey, "strategy")
	exec := Execution{
		ID: ID(cfg.SourceID, "execution", runDir), SourceID: cfg.SourceID,
		StationID: cfg.StationID, SourceRunID: path.Base(runDir),
		RunIDType: "batch_folder", PipelineIDStatus: "unknown", BatchPath: runDir,
	}
	kind := KindProcessing
	if path.Base(file.Path) == "TestPlanReview.md" {
		kind = KindAssessment
		if doc.Score == nil || doc.Pass == nil || strings.TrimSpace(doc.Verdict) == "" {
			return built{}, fmt.Errorf("test plan review has no score, pass or verdict")
		}
		if math.IsNaN(*doc.Score) || math.IsInf(*doc.Score, 0) || *doc.Score < 0 {
			return built{}, fmt.Errorf("test plan review has invalid score")
		}
		if utf8.RuneCountInString(doc.Verdict) > 64 {
			return built{}, fmt.Errorf("test plan review verdict exceeds 64 characters")
		}
	} else if utf8.RuneCountInString(doc.Status) > 255 {
		return built{}, fmt.Errorf("test plan status exceeds 255 characters")
	}
	selector := "frontmatter"
	id := ObservationID(cfg.SourceID, file.BlobID, file.Path, selector, kind)
	obs := baseObservation(cfg, file, id, kind, subject, exec.ID, "git-test-plan-v0.1", "structured_artifact", selector)
	obs.Evidence = []Evidence{evidence(cfg, file, id, selector)}
	obs.Unknowns = standardUnknowns(id, true)
	fields := map[string]any{"source_key": doc.SourceKey, "feature": doc.Feature}
	if kind == KindAssessment {
		obs.AssessmentTotal = doc.Score // No score scale is declared by the source.
		obs.RawVerdict = doc.Verdict
		fields["score"], fields["pass"], fields["verdict"] = *doc.Score, *doc.Pass, doc.Verdict
	} else {
		obs.RawResult = doc.Status
		fields["status"] = doc.Status
		fields["plan_uri"] = blobURI(cfg, file)
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		return built{}, err
	}
	obs.Extensions = string(encoded)
	return built{observations: []Observation{obs}, workItems: []WorkItem{subject}, execution: &exec}, nil
}
