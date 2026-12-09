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
	"path"
	"regexp"
	"strings"
)

var epicTaskName = regexp.MustCompile(`^[A-Z][A-Z0-9]+-\d+-E\d+\.md$`)

// TreeEntry is one GitLab repository tree item.
type TreeEntry struct {
	ID   string
	Path string
	Type string
	Mode string
}

func hasSegment(path, segment string) bool {
	for _, part := range strings.Split(path, "/") {
		if part == segment {
			return true
		}
	}
	return false
}

func underPrefix(path, prefix string) bool {
	prefix = strings.Trim(prefix, "/")
	if prefix == "" {
		return true
	}
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

func skippedPath(path string) bool {
	return hasSegment(path, "current") || hasSegment(path, "latest")
}

// IsUsagePath selects only run-level summaries, never raw telemetry.
func IsUsagePath(path string) bool {
	return !skippedPath(path) && strings.HasSuffix(path, "/telemetry/usage.json")
}

func isPipelineData(path string) bool {
	return strings.HasSuffix(path, "/pipeline-data.json")
}

func isStratTask(path string) bool {
	return strings.Contains(path, "/strat-tasks/") && strings.HasSuffix(path, ".md")
}

func isTestPlanPath(filePath string) bool {
	name := path.Base(filePath)
	if name != "TestPlan.md" && name != "TestPlanReview.md" {
		return false
	}
	// A plan is directly under its feature directory, beneath a run directory.
	run := path.Base(path.Dir(path.Dir(filePath)))
	return testPlanFolder.MatchString(run) || folderPattern.MatchString(run)
}

func epicPath(filePath string) string {
	dir := path.Dir(filePath)
	name := path.Base(filePath)
	switch {
	case strings.HasSuffix(dir, "/epic-tasks"):
		if epicTaskName.MatchString(name) {
			return "epic"
		}
		if strings.HasSuffix(name, "-decomposition.md") {
			return "decomposition"
		}
	case strings.HasSuffix(dir, "/epic-reviews") && strings.HasSuffix(name, "-decomp-review.md"):
		return "review"
	case strings.HasSuffix(dir, "/decompose-runs") && strings.HasSuffix(name, ".yaml"):
		return "run"
	}
	return ""
}

// The repository also contains initiative reports and issue snapshots. Only
// timestamped RFE run reports are result artifacts for this parser.
func isAutofixRun(pathValue string) bool {
	dir := path.Dir(pathValue)
	run := path.Base(path.Dir(dir))
	return strings.HasSuffix(dir, "/auto-fix-runs") &&
		!hasSegment(pathValue, "initiative-rhaistrat") &&
		folderPattern.MatchString(run) && path.Base(pathValue) == run+".yaml"
}

// Matches reports whether this parser owns the path.
func Matches(parser, path string) bool {
	if path == "" || skippedPath(path) {
		return false
	}
	switch parser {
	case ParserRFE:
		return strings.HasSuffix(path, ".result.md")
	case ParserStrat:
		return isPipelineData(path) || isStratTask(path)
	case ParserEpic:
		return epicPath(path) != ""
	case ParserAutofix:
		return isAutofixRun(path)
	case ParserTestPlan:
		return isTestPlanPath(path)
	default:
		return false
	}
}

// BatchDir is the timestamped directory that contains a strategy artifact.
func BatchDir(path string) string {
	if i := strings.Index(path, "/strat-tasks/"); i >= 0 {
		return path[:i]
	}
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[:i]
	}
	return ""
}

// SelectPaths keeps parser-owned blobs under prefix and drops strat-tasks
// in a batch that also has pipeline-data.json.
func SelectPaths(parser, prefix string, entries []TreeEntry, usage ...bool) []TreeEntry {
	selected := make([]TreeEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.Type != "" && entry.Type != "blob" {
			continue
		}
		if entry.Mode == "120000" {
			continue
		}
		includeUsage := len(usage) > 0 && usage[0] && IsUsagePath(entry.Path)
		if !underPrefix(entry.Path, prefix) || (!Matches(parser, entry.Path) && !includeUsage) {
			continue
		}
		selected = append(selected, entry)
	}
	if parser != ParserStrat {
		return selected
	}
	batches := map[string]bool{}
	for _, entry := range selected {
		if isPipelineData(entry.Path) {
			batches[BatchDir(entry.Path)] = true
		}
	}
	filtered := make([]TreeEntry, 0, len(selected))
	for _, entry := range selected {
		if isStratTask(entry.Path) && batches[BatchDir(entry.Path)] {
			continue
		}
		filtered = append(filtered, entry)
	}
	return filtered
}
