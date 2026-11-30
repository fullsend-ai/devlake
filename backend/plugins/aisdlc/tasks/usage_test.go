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
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/apache/devlake/core/errors"
	mockdal "github.com/apache/devlake/mocks/core/dal"
	mocklog "github.com/apache/devlake/mocks/core/log"
	mockplugin "github.com/apache/devlake/mocks/core/plugin"
	"github.com/apache/devlake/plugins/aisdlc/models"
	"github.com/apache/devlake/plugins/aisdlc/tasks/parse"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func usageTestFile(t *testing.T) parse.File {
	t.Helper()
	body, err := os.ReadFile("testdata/usage/usage.json")
	require.NoError(t, err)
	return parse.File{
		Path: "run/telemetry/usage.json", BlobID: "first", Body: string(body),
		CollectedAt: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC),
	}
}

func TestCurrentUsageRevisionAndRetry(t *testing.T) {
	cfg := parse.Config{SourceID: "source", TenantID: "tenant", ProjectPath: "group/results"}
	file := usageTestFile(t)
	first := parse.ParseUsage(cfg, file)
	file.BlobID = "corrected"
	file.CollectedAt = file.CollectedAt.Add(time.Hour)
	file.Body = strings.ReplaceAll(file.Body, "2.925981", "3.000001")
	corrected := parse.ParseUsage(cfg, file)
	for _, reports := range [][]parse.UsageReport{{first, corrected}, {corrected, first}, {corrected, first, corrected}} {
		runs, diagnostics := currentUsageRuns(reports)
		require.Empty(t, diagnostics)
		require.Len(t, runs, 1)
		require.Equal(t, corrected.ID, runs[0].Report.ID)
	}
	file.Path = "retry/telemetry/usage.json"
	file.Body = strings.ReplaceAll(file.Body, "18147874639", "18147874640")
	retry := parse.ParseUsage(cfg, file)
	runs, diagnostics := currentUsageRuns([]parse.UsageReport{first, corrected, retry})
	require.Empty(t, diagnostics)
	require.Len(t, runs, 2)
}

func TestCurrentUsageCopiesAndConflicts(t *testing.T) {
	cfg := parse.Config{SourceID: "source"}
	file := usageTestFile(t)
	first := parse.ParseUsage(cfg, file)
	file.Path = "copy/telemetry/usage.json"
	file.BlobID = "copy"
	file.Body = strings.ReplaceAll(file.Body, "\n", "")
	copy := parse.ParseUsage(cfg, file)
	runs, diagnostics := currentUsageRuns([]parse.UsageReport{first, copy})
	require.Empty(t, diagnostics)
	require.Len(t, runs, 1)
	require.False(t, runs[0].Conflicted)
	file.Body = strings.ReplaceAll(file.Body, "2.925981", "99")
	conflict := parse.ParseUsage(cfg, file)
	runs, diagnostics = currentUsageRuns([]parse.UsageReport{first, conflict})
	require.Len(t, runs, 1)
	require.True(t, runs[0].Conflicted)
	require.NotEmpty(t, diagnostics)
}

func TestCurrentUsageRepairedNaNAndExplicitNullDoNotConflict(t *testing.T) {
	cfg := parse.Config{SourceID: "source"}
	file := usageTestFile(t)
	body := file.Body
	file.Path, file.BlobID = "nan/telemetry/usage.json", "nan"
	file.Body = strings.Replace(body, `"cost_usd": 2.925981`, `"cost_usd": NaN`, 1)
	nan := parse.ParseUsage(cfg, file)
	file.Path, file.BlobID = "null/telemetry/usage.json", "null"
	file.Body = strings.Replace(body, `"cost_usd": 2.925981`, `"cost_usd": null`, 1)
	null := parse.ParseUsage(cfg, file)
	require.Equal(t, "partial", nan.ValidationState)
	require.Nil(t, nan.Totals.CostUSD)
	require.Nil(t, null.Totals.CostUSD)
	runs, _ := currentUsageRuns([]parse.UsageReport{nan, null})
	require.Len(t, runs, 1)
	require.False(t, runs[0].Conflicted)
}

func TestCurrentUsageMalformedCorrectionDoesNotResurrectOldCost(t *testing.T) {
	cfg := parse.Config{SourceID: "source"}
	file := usageTestFile(t)
	first := parse.ParseUsage(cfg, file)
	file.BlobID, file.Body = "unreadable", ""
	file.CollectedAt = file.CollectedAt.Add(time.Hour)
	malformed := parse.ParseUsage(cfg, file)
	runs, _ := currentUsageRuns([]parse.UsageReport{malformed, first})
	require.Len(t, runs, 1)
	require.Equal(t, malformed.ID, runs[0].Report.ID)
	require.Nil(t, runs[0].Report.Totals.CostUSD)
}

func TestExtractUsageKeepsEarlierRunsAcrossIncrementalSyncs(t *testing.T) {
	db, tx := mockdal.NewDal(t), mockdal.NewTransaction(t)
	ctx := mockplugin.NewSubTaskContext(t)
	cfg := &models.AisdlcScopeConfig{
		TenantId: "tenant", SourceId: "source", StationId: "epic",
		UsageMode: "summary", CollectionMode: models.CollectionModeIncremental, PathPrefix: "epic",
	}
	data := &AisdlcTaskData{Connection: &models.AisdlcConnection{}, Options: &AisdlcOptions{
		FullName: "group/epic", ScopeConfig: cfg,
	}}
	data.Connection.ID = 7
	ctx.On("GetData").Return(data)
	ctx.On("GetDal").Return(db)

	var raws []models.AisdlcRawFile
	reports := make(map[string]models.AisdlcUsageReport)
	pointers := make(map[string]models.AisdlcUsageRun)
	db.On("All", mock.AnythingOfType("*[]models.AisdlcRawFile"), mock.Anything).Run(func(args mock.Arguments) {
		*args[0].(*[]models.AisdlcRawFile) = append([]models.AisdlcRawFile(nil), raws...)
	}).Return(nil)
	db.On("Begin").Return(tx)
	tx.On("CreateOrUpdate", mock.AnythingOfType("*models.AisdlcUsageReport")).Run(func(args mock.Arguments) {
		row := *args[0].(*models.AisdlcUsageReport)
		reports[row.Id] = row
	}).Return(nil)
	tx.On("Delete", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		if _, ok := args[0].(*models.AisdlcUsageRun); ok {
			clear(pointers) // saveUsage replaces all current pointers for this project
		}
	}).Return(nil)
	tx.On("Create", mock.Anything).Run(func(args mock.Arguments) {
		if row, ok := args[0].(*models.AisdlcUsageRun); ok {
			pointers[row.Id] = *row
		}
	}).Return(nil)
	tx.On("Commit").Return(nil)
	tx.On("Rollback").Return(nil)

	file := usageTestFile(t)
	var firstID string
	for i, name := range []string{
		"2026-11-25T21-08-19Z", "2026-11-26T21-08-19Z", "2026-11-27T21-08-19Z",
	} {
		raws = append(raws, models.AisdlcRawFile{
			FilePath:    "epic/" + name + "/telemetry/usage.json",
			BlobId:      "blob-" + name,
			Body:        strings.ReplaceAll(file.Body, "18147874639", "1814787464"+strconv.Itoa(i)),
			CollectedAt: file.CollectedAt.Add(time.Duration(i) * time.Hour),
		})
		require.Nil(t, ExtractUsage(ctx), "sync %d", i+1)
		require.Len(t, pointers, i+1)
		if i == 0 {
			for _, row := range pointers {
				firstID = row.Id
			}
		}
		require.Contains(t, pointers, firstID, "earlier run must remain visible after sync %d", i+1)
		require.Equal(t, "2.925981", *reports[pointers[firstID].ReportId].CostUSD)
	}

	// Narrowing the same scope to a single newer folder reproduces the staging
	// symptom: report history remains, but the current-run pointer is removed.
	cfg.PathPrefix = "epic/2026-11-27T21-08-19Z"
	require.Nil(t, ExtractUsage(ctx))
	require.Len(t, pointers, 1)
	require.NotContains(t, pointers, firstID)
	require.Len(t, reports, 3)
}

func TestExtractUsageContinuesAndWritesValidSiblings(t *testing.T) {
	db, tx := mockdal.NewDal(t), mockdal.NewTransaction(t)
	ctx, logger := mockplugin.NewSubTaskContext(t), mocklog.NewLogger(t)
	cfg := &models.AisdlcScopeConfig{TenantId: "tenant", SourceId: "source", StationId: "station", UsageMode: "summary"}
	data := &AisdlcTaskData{Connection: &models.AisdlcConnection{}, Options: &AisdlcOptions{FullName: "group/results", ScopeConfig: cfg}}
	data.Connection.ID = 7
	ctx.On("GetData").Return(data)
	ctx.On("GetDal").Return(db)
	ctx.On("GetLogger").Return(logger)
	file := usageTestFile(t)
	db.On("All", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		*args[0].(*[]models.AisdlcRawFile) = []models.AisdlcRawFile{
			{FilePath: file.Path, Body: strings.Replace(file.Body, `"cost_usd": 2.925981`, `"cost_usd": NaN`, 1), BlobId: "partial", CollectedAt: file.CollectedAt},
			{FilePath: "bad/telemetry/usage.json", Body: "{broken", BlobId: "broken", CollectedAt: file.CollectedAt},
			{FilePath: "valid/telemetry/usage.json", Body: file.Body, BlobId: "valid", CollectedAt: file.CollectedAt},
		}
	}).Return(nil)
	logger.On("Error", nil, mock.Anything, mock.Anything).Return()
	db.On("Begin").Return(tx)
	var saved []models.AisdlcUsageReport
	tx.On("CreateOrUpdate", mock.Anything).Run(func(args mock.Arguments) {
		saved = append(saved, *args[0].(*models.AisdlcUsageReport))
	}).Return(nil)
	tx.On("Delete", mock.Anything, mock.Anything).Return(nil)
	tx.On("Create", mock.Anything).Return(nil)
	tx.On("Commit").Return(nil).Once()
	tx.On("Rollback").Return(nil).Once()
	db.On("First", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		*args[0].(*models.AisdlcCheckpoint) = models.AisdlcCheckpoint{Id: "checkpoint", ErrorMessage: "download error"}
	}).Return(nil)
	db.On("Update", mock.MatchedBy(func(row *models.AisdlcCheckpoint) bool {
		return strings.Contains(row.ErrorMessage, "download error") && strings.Contains(row.ErrorMessage, "non-finite")
	})).Return(nil)
	require.Nil(t, ExtractUsage(ctx))
	require.Len(t, saved, 3)
	require.Nil(t, saved[0].CostUSD)
	require.EqualValues(t, 505, *saved[0].InputTokens)
	require.Equal(t, "invalid", saved[1].ValidationState)
	require.Equal(t, "2.925981", *saved[2].CostUSD)
	for _, report := range saved {
		require.Equal(t, scopeRawParams(7, "group/results"), report.RawDataParams)
	}
}

func TestUsageDatabaseErrorsAreNotSwallowed(t *testing.T) {
	db, tx := mockdal.NewDal(t), mockdal.NewTransaction(t)
	db.On("Begin").Return(tx)
	writeErr := errors.Default.New("database unavailable")
	tx.On("CreateOrUpdate", mock.Anything).Return(writeErr).Once()
	tx.On("Rollback").Return(nil).Once()
	file := usageTestFile(t)
	report := parse.ParseUsage(parse.Config{SourceID: "source"}, file)
	err := saveUsage(db, 1, "group/results", &models.AisdlcScopeConfig{}, []parse.UsageReport{report}, nil)
	require.Equal(t, writeErr, err)
	tx.AssertNotCalled(t, "Commit")
}
