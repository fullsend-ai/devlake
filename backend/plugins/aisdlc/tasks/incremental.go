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
	stderrors "errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/apache/devlake/plugins/aisdlc/models"
	"github.com/apache/devlake/plugins/aisdlc/tasks/parse"
)

const (
	runTimestampLayout    = "20060102-150405"
	runUTCTimestampLayout = "2006-01-02T15-04-05Z"
	jobRunPrefix          = "run-gitlab-job-"
	testPlanRunLayout     = "timestamp-strategy"
)

const maxCheckpointRunLength = 64 // AisdlcCheckpoint.PendingRun and RunWatermark

var testPlanRunName = regexp.MustCompile(`^(\d{8}-\d{6})-[A-Z][A-Z0-9]+-\d+$`)

// runLayoutError reports a repository layout that incremental collection cannot
// order. It is a configuration problem, not a transport failure.
type runLayoutError struct{ message string }

func (e *runLayoutError) Error() string { return e.message }

func newRunLayoutError(format string, args ...any) error {
	return &runLayoutError{message: fmt.Sprintf(format, args...)}
}

func isRunLayoutError(err error) bool {
	var layoutErr *runLayoutError
	return stderrors.As(err, &layoutErr)
}

// runID finds a supported run directory, not a run-like filename.
func runID(path string) string {
	parts := strings.Split(path, "/")
	for _, part := range parts[:len(parts)-1] {
		if runStyle(part) != "" {
			return part
		}
	}
	return ""
}

func runStyle(run string) string {
	if len(run) == len(runTimestampLayout) && run[8] == '-' && validDigits(run[:8]+run[9:]) {
		if _, err := time.Parse(runTimestampLayout, run); err == nil {
			return runTimestampLayout
		}
	}
	if len(run) == len(runUTCTimestampLayout) {
		if _, err := time.Parse(runUTCTimestampLayout, run); err == nil {
			return runUTCTimestampLayout
		}
	}
	if match := testPlanRunName.FindStringSubmatch(run); match != nil {
		if _, err := time.Parse(runTimestampLayout, match[1]); err == nil {
			return testPlanRunLayout
		}
	}
	if strings.HasPrefix(run, jobRunPrefix) {
		number := strings.TrimPrefix(run, jobRunPrefix)
		if number != "" && validDigits(number) {
			if _, err := strconv.ParseUint(number, 10, 64); err == nil {
				return jobRunPrefix
			}
		}
	}
	return ""
}

// selectedRunStyle filters run directories before they enter ordering. Empty
// selection retains the existing strict mixed-style behavior.
func selectedRunStyle(run, selection string) bool {
	switch selection {
	case models.RunStyleJob:
		return runStyle(run) == jobRunPrefix
	case models.RunStyleTimestamp:
		return runStyle(run) == runTimestampLayout || runStyle(run) == runUTCTimestampLayout || runStyle(run) == testPlanRunLayout
	default:
		return true
	}
}

func compareRuns(a, b string) (int, error) {
	if a == "" || b == "" {
		return strings.Compare(a, b), nil
	}
	aStyle, bStyle := runStyle(a), runStyle(b)
	if aStyle != bStyle {
		if !isCompactTimestampStyle(aStyle) || !isCompactTimestampStyle(bStyle) {
			return 0, newRunLayoutError("incremental AISDLC collection cannot order mixed run folder styles (%s, %s)", a, b)
		}
	}
	if aStyle == jobRunPrefix {
		aID, _ := strconv.ParseUint(strings.TrimPrefix(a, jobRunPrefix), 10, 64)
		bID, _ := strconv.ParseUint(strings.TrimPrefix(b, jobRunPrefix), 10, 64)
		switch {
		case aID < bID:
			return -1, nil
		case aID > bID:
			return 1, nil
		}
		return 0, nil
	}
	return strings.Compare(a, b), nil
}

// compareReplayRuns treats all compact runs with the same timestamp as equal
// for selection, irrespective of how their full names sort in the checkpoint.
func compareReplayRuns(a, b string) (int, error) {
	n := len(runTimestampLayout)
	if len(a) >= n && len(b) >= n && a[:n] == b[:n] &&
		isCompactTimestampStyle(runStyle(a)) && isCompactTimestampStyle(runStyle(b)) {
		return 0, nil
	}
	return compareRuns(a, b)
}

func isCompactTimestampStyle(style string) bool {
	return style == runTimestampLayout || style == testPlanRunLayout
}

func validDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// selectIncrementalRuns seeds from the newest selected run, then selects runs
// at or after the watermark, including compact runs with the same timestamp.
func selectIncrementalRuns(entries []parse.TreeEntry, watermark string) ([]parse.TreeEntry, string, error) {
	latest := watermark
	for _, entry := range entries {
		run := runID(entry.Path)
		if run == "" {
			return nil, "", newRunLayoutError("incremental AISDLC collection requires YYYYMMDD-HHMMSS, YYYYMMDD-HHMMSS-Strategy, YYYY-MM-DDTHH-MM-SSZ, or run-gitlab-job-<number> folders: %s", entry.Path)
		}
		if latest == "" {
			latest = run
		} else {
			cmp, err := compareRuns(run, latest)
			if err != nil {
				return nil, "", err
			}
			if cmp > 0 {
				latest = run
			}
		}
	}
	if watermark == "" {
		watermark = latest
	}
	selected := make([]parse.TreeEntry, 0, len(entries))
	for _, entry := range entries {
		run := runID(entry.Path)
		cmp, err := compareReplayRuns(run, watermark)
		if err != nil {
			return nil, "", err
		}
		if cmp >= 0 {
			if len(run) > maxCheckpointRunLength {
				return nil, "", newRunLayoutError("incremental AISDLC run folder name exceeds the %d-character checkpoint limit: %s", maxCheckpointRunLength, run)
			}
			selected = append(selected, entry)
		}
	}
	return selected, latest, nil
}
