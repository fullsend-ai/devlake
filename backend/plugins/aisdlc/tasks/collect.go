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
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/plugins/aisdlc/models"
	"github.com/apache/devlake/plugins/aisdlc/tasks/parse"
)

var CollectFilesMeta = plugin.SubTaskMeta{
	Name:             "collectFiles",
	EntryPoint:       CollectFiles,
	EnabledByDefault: true,
	Description:      "Read station artifacts from a GitLab project",
	DomainTypes:      []string{plugin.DOMAIN_TYPE_CODE},
}

// CollectFiles lists and stores artifact blobs. The checkpoint is separate from observations.
func CollectFiles(taskCtx plugin.SubTaskContext) errors.Error {
	ctx := taskCtx.GetContext()
	db := taskCtx.GetDal()
	logger := taskCtx.GetLogger()
	data := taskCtx.GetData().(*AisdlcTaskData)
	cfg := data.Options.ScopeConfig
	projectPath := data.Options.FullName

	glConn, err := LoadGitlabConnection(db, data.Connection.GitlabConnectionId)
	if err != nil {
		return err
	}
	client, clientErr := NewGitlabClient(ctx, glConn.Endpoint, glConn.Token)
	if clientErr != nil {
		return errors.Default.Wrap(clientErr, "gitlab client")
	}
	branch := cfg.Branch
	if branch == "" {
		project, projectErr := client.GetProject(ctx, projectPath)
		if projectErr != nil {
			return errors.Default.Wrap(projectErr, "gitlab project")
		}
		branch = project.DefaultBranch
	}
	if branch == "" {
		branch = "main"
	}
	commit, commitErr := client.BranchCommit(ctx, projectPath, branch)
	if commitErr != nil {
		return errors.Default.Wrap(commitErr, "gitlab branch commit")
	}
	var previous *models.AisdlcCheckpoint
	if cfg.Incremental() {
		if cfg.PathPrefix != "" && runID(strings.Trim(cfg.PathPrefix, "/")+"/artifact") != "" {
			return errors.BadInput.New("incremental AISDLC collection requires a stable parent directory pathPrefix, not a run path")
		}
		previous = &models.AisdlcCheckpoint{}
		loadErr := db.First(previous, dal.Where(
			"id = ? AND connection_id = ?", checkpointID(data.Connection.ID, projectPath), data.Connection.ID,
		))
		if loadErr != nil {
			if !db.IsErrorNotFound(loadErr) {
				return loadErr
			}
			previous = nil
		}
	}
	var state *incrementalState
	if cfg.Incremental() {
		state = &incrementalState{pathPrefix: cfg.PathPrefix, runStyle: cfg.RunStyle}
		if previous != nil && previous.CollectionMode == models.CollectionModeIncremental &&
			previous.Branch == branch && previous.PathPrefix == cfg.PathPrefix &&
			previous.RunStyle == cfg.RunStyle {
			state.watermark = previous.RunWatermark
			// A first sync with partial failures has no successful watermark yet.
			// Keep its original starting run so a newer publication cannot
			// cause the failed first run to be skipped.
			if state.watermark == "" {
				state.selectionFloor = previous.PendingRun
			}
		}
	}
	// List and download the same commit. A branch name can move between the two calls.
	var entries []parse.TreeEntry
	var listErr error
	if state == nil {
		entries, listErr = client.ListBlobs(ctx, projectPath, commit, cfg.PathPrefix, cfg.Parser, cfg.UsageEnabled())
	} else {
		entries, state.pending, listErr = client.ListIncrementalBlobs(
			ctx, projectPath, commit, cfg.PathPrefix, cfg.Parser, cfg.UsageEnabled(), state.floor(), cfg.RunStyle,
		)
	}
	if listErr != nil {
		if !cfg.Incremental() {
			_ = saveCheckpoint(db, data.Connection.ID, projectPath, commit, branch, downloadCounts{}, []string{listErr.Error()}, nil)
		}
		if isRunLayoutError(listErr) {
			return errors.BadInput.Wrap(listErr, "gitlab tree")
		}
		return errors.Default.Wrap(listErr, "gitlab tree")
	}
	if state != nil {
		// ListIncrementalBlobs already discovered and filtered the runs. This
		// pass is a defensive check that every selected entry sits in a supported
		// run folder at or after the floor; it must agree with the listing above.
		var selectErr error
		entries, state.pending, selectErr = selectIncrementalRuns(entries, state.floor())
		if selectErr != nil {
			return errors.BadInput.Wrap(selectErr, "select AISDLC runs")
		}
		// Until a clean sync advances the watermark, keep the original retry
		// floor as the pending run. Otherwise a newer run would replace it and a
		// run that keeps failing could fall below the next selection floor.
		if state.watermark == "" && state.selectionFloor != "" {
			state.pending = state.selectionFloor
		}
		// Persist the retry floor of a first selection before downloading, so an
		// interrupted first sync cannot lose its starting run to a newer one.
		// RunWatermark stays empty until CheckDownloads succeeds.
		if state.watermark == "" && state.selectionFloor == "" && state.pending != "" {
			if saveErr := saveCheckpoint(db, data.Connection.ID, projectPath, commit, branch, downloadCounts{}, nil, state); saveErr != nil {
				return saveErr
			}
		}
	}

	collectedAt := time.Now().UTC()
	var failures []string
	counts := downloadCounts{files: len(entries)}
	for _, entry := range entries {
		isSummary := cfg.UsageEnabled() && parse.IsUsagePath(entry.Path)
		if isSummary {
			counts.summaries++
		}
		rawID := parse.ID("raw", fmt.Sprintf("%d", data.Connection.ID), projectPath, entry.Path, entry.ID)
		existing := &models.AisdlcRawFile{}
		findErr := db.First(existing, dal.Where("id = ? AND connection_id = ?", rawID, data.Connection.ID))
		if findErr != nil && !db.IsErrorNotFound(findErr) {
			return findErr
		}
		if findErr == nil && existing.BlobId == entry.ID && existing.Body != "" {
			existing.CommitSha = commit
			existing.CollectedAt = collectedAt
			existing.RawDataParams = scopeRawParams(data.Connection.ID, projectPath)
			if updateErr := db.Update(existing); updateErr != nil {
				return updateErr
			}
			continue
		}
		body, rawErr := client.GetRaw(ctx, projectPath, commit, entry.Path)
		if rawErr != nil {
			if ctx.Err() != nil {
				return errors.Default.Wrap(ctx.Err(), "collection cancelled")
			}
			logger.Error(rawErr, "failed to download %s; continuing", entry.Path)
			failures = append(failures, entry.Path+": "+rawErr.Error())
			counts.failed++
			if isSummary {
				counts.failedSummaries++
			}
			// Record the observed revision even when its body is unavailable.
			// This prevents extraction from treating an older blob as current.
			// Empty bodies are retried by the next collection.
			body = ""
		}
		row := &models.AisdlcRawFile{
			NoPKModel:    scopeStamp(data.Connection.ID, projectPath),
			Id:           rawID,
			ConnectionId: data.Connection.ID,
			ProjectPath:  projectPath,
			FilePath:     entry.Path,
			CommitSha:    commit,
			BlobId:       entry.ID,
			Body:         body,
			CollectedAt:  collectedAt,
		}
		if saveErr := db.CreateOrUpdate(row); saveErr != nil {
			return saveErr
		}
	}
	if saveErr := saveCheckpoint(db, data.Connection.ID, projectPath, commit, branch, counts, failures, state); saveErr != nil {
		return saveErr
	}
	return nil
}

type incrementalState struct {
	pathPrefix     string
	runStyle       string
	watermark      string
	selectionFloor string
	pending        string
}

func (s *incrementalState) floor() string {
	if s.watermark != "" {
		return s.watermark
	}
	return s.selectionFloor
}

type downloadCounts struct {
	files           int
	failed          int
	summaries       int
	failedSummaries int
}

// LoadGitlabConnection reads token and endpoint from the GitLab plugin's connection table.
func LoadGitlabConnection(db dal.Dal, id uint64) (*GitlabConnLookup, errors.Error) {
	var glConn GitlabConnLookup
	if err := db.First(&glConn, dal.Where("id = ?", id)); err != nil {
		return nil, errors.Default.Wrap(err, fmt.Sprintf("gitlab connection %d not found", id))
	}
	if glConn.Token == "" {
		return nil, errors.BadInput.New("referenced gitlab connection has no token")
	}
	if glConn.Endpoint == "" {
		glConn.Endpoint = "https://gitlab.com/api/v4"
	}
	return &glConn, nil
}

func saveCheckpoint(db dal.Dal, connectionID uint64, projectPath, commit, branch string, counts downloadCounts, failures []string, state *incrementalState) errors.Error {
	row := &models.AisdlcCheckpoint{
		NoPKModel:           scopeStamp(connectionID, projectPath),
		Id:                  checkpointID(connectionID, projectPath),
		ConnectionId:        connectionID,
		ProjectPath:         projectPath,
		ExaminedRevision:    commit,
		Branch:              branch,
		FileCount:           counts.files,
		DownloadFailures:    counts.failed,
		SummaryFiles:        counts.summaries,
		SummaryFailures:     counts.failedSummaries,
		ResultParseFailures: 0,
		ErrorMessage:        checkpointDiagnostics(failures),
		CollectedAt:         time.Now().UTC(),
	}
	if state != nil {
		row.CollectionMode = models.CollectionModeIncremental
		row.PathPrefix = state.pathPrefix
		row.RunStyle = state.runStyle
		row.RunWatermark = state.watermark
		row.PendingRun = state.pending
	}
	return db.CreateOrUpdate(row)
}

// MySQL TEXT holds at most 65,535 bytes. Leave space for future diagnostics
// and retain complete per-file errors in logs and usage validation details in reports.
const checkpointMessageBytes = 4096

func checkpointDiagnostics(messages []string) string {
	if len(messages) == 0 {
		return ""
	}
	samples := messages
	if len(samples) > 3 {
		samples = samples[:3]
	}
	return truncateCheckpoint(fmt.Sprintf("%d diagnostic(s): %s", len(messages), strings.Join(samples, "\n")))
}

func truncateCheckpoint(message string) string {
	if len(message) <= checkpointMessageBytes {
		return message
	}
	const suffix = "... [truncated]"
	limit := checkpointMessageBytes - len(suffix)
	for !utf8.RuneStart(message[limit]) {
		limit--
	}
	return message[:limit] + suffix
}

func checkpointID(connectionID uint64, projectPath string) string {
	return parse.ID("checkpoint", fmt.Sprintf("%d", connectionID), projectPath)
}

// appendCheckpointError records a later failure without clearing the revision collect stored.
func appendCheckpointError(db dal.Dal, connectionID uint64, projectPath, message string) errors.Error {
	row := &models.AisdlcCheckpoint{}
	err := db.First(row, dal.Where("id = ? AND connection_id = ?", checkpointID(connectionID, projectPath), connectionID))
	if err != nil {
		if db.IsErrorNotFound(err) {
			return nil
		}
		return err
	}
	if row.ErrorMessage != "" {
		row.ErrorMessage += "\n"
	}
	row.ErrorMessage += message
	row.ErrorMessage = truncateCheckpoint(row.ErrorMessage)
	row.RawDataParams = scopeRawParams(connectionID, projectPath)
	return db.Update(row)
}
