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
	"strconv"
	"strings"
	"time"

	"github.com/apache/devlake/plugins/aisdlc/tasks/parse"
)

const runTimestampLayout = "20060102-150405"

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
		if len(part) == len(runTimestampLayout) &&
			part[8] == '-' && validDigits(part[:8]+part[9:]) {
			if _, err := time.Parse(runTimestampLayout, part); err == nil {
				return part
			}
		}
		const jobPrefix = "run-gitlab-job-"
		if strings.HasPrefix(part, jobPrefix) {
			number := strings.TrimPrefix(part, jobPrefix)
			if number != "" && validDigits(number) {
				if _, err := strconv.ParseUint(number, 10, 64); err == nil {
					return part
				}
			}
		}
	}
	return ""
}

func compareRuns(a, b string) (int, error) {
	if a == "" || b == "" {
		return strings.Compare(a, b), nil
	}
	aJob, bJob := strings.HasPrefix(a, "run-gitlab-job-"), strings.HasPrefix(b, "run-gitlab-job-")
	if aJob != bJob {
		return 0, newRunLayoutError("incremental AISDLC collection cannot order mixed timestamp and GitLab job run folders (%s, %s)", a, b)
	}
	if aJob {
		aID, _ := strconv.ParseUint(strings.TrimPrefix(a, "run-gitlab-job-"), 10, 64)
		bID, _ := strconv.ParseUint(strings.TrimPrefix(b, "run-gitlab-job-"), 10, 64)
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

func validDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// selectIncrementalRuns seeds from the newest selected run, then selects that
// run and all newer ones. Replaying the watermark run retries failed bodies and
// catches corrections without re-downloading unchanged blobs.
func selectIncrementalRuns(entries []parse.TreeEntry, watermark string) ([]parse.TreeEntry, string, error) {
	latest := watermark
	for _, entry := range entries {
		run := runID(entry.Path)
		if run == "" {
			return nil, "", newRunLayoutError("incremental AISDLC collection requires YYYYMMDD-HHMMSS or run-gitlab-job-<number> folders: %s", entry.Path)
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
		cmp, err := compareRuns(runID(entry.Path), watermark)
		if err != nil {
			return nil, "", err
		}
		if cmp >= 0 {
			selected = append(selected, entry)
		}
	}
	return selected, latest, nil
}
