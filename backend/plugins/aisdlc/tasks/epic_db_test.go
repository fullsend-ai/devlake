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
	"strings"
	"testing"
	"time"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/impls/dalgorm"
	"github.com/apache/devlake/plugins/aisdlc/models"
	"github.com/apache/devlake/plugins/aisdlc/models/migrationscripts"
	"github.com/apache/devlake/plugins/aisdlc/tasks/parse"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type captureExecutionDal struct {
	dal.Dal
	execution *models.AisdlcExecution
}

func (d *captureExecutionDal) CreateOrUpdate(entity interface{}, _ ...dal.Clause) errors.Error {
	d.execution = entity.(*models.AisdlcExecution)
	return nil
}

// Runs without a database: the empty batch must reach the execution write,
// rather than relying on the per-Strategy observation loop to persist timing.
func TestSaveEmptyEpicRunExecution(t *testing.T) {
	const run = "2026-12-03T21-07-27Z"
	const project = "group/epic-empty"
	cfg := &models.AisdlcScopeConfig{
		TenantId: "tenant", SourceId: "epic-empty-test", StationId: "epic-decomposer",
		Parser: parse.ParserEpic,
	}
	file := parse.File{
		Path:   run + "/decompose-runs/" + run + ".yaml",
		BlobID: "empty-run-blob", CommitSHA: "source-commit",
		Body: `started: '2026-12-03T21:07:27Z'
completed: '2026-12-03T21:16:50Z'
batch_size: 50
total: 0
results: []
`,
	}
	set := parse.Parse(parse.Config{
		SourceID: cfg.SourceId, StationID: cfg.StationId,
		Parser: cfg.Parser, ProjectPath: project,
	}, []parse.File{file})
	require.Empty(t, set.FileErrors)
	require.Empty(t, set.Observations)
	require.Empty(t, set.WorkItems)
	require.Len(t, set.Executions, 1)
	d := &captureExecutionDal{}
	require.Nil(t, saveDraft(d, 987655, project, cfg, set))
	require.NotNil(t, d.execution)
	require.Equal(t, scopeRawParams(987655, project), d.execution.RawDataParams)
	require.Equal(t, "2026-12-03T21:07:27Z", d.execution.StartedAtRaw)
	require.Equal(t, "2026-12-03T21:16:50Z", d.execution.CompletedAtRaw)
	require.Equal(t, time.Date(2026, 12, 3, 21, 7, 27, 0, time.UTC), *d.execution.StartedAt)
	require.Equal(t, time.Date(2026, 12, 3, 21, 16, 50, 0, time.UTC), *d.execution.CompletedAt)
	require.EqualValues(t, 563000, *d.execution.DurationMs)
	require.Equal(t, 50, *d.execution.BatchSize)
	require.Equal(t, 0, *d.execution.Total)
}

func TestSaveEmptyAutofixRunExecution(t *testing.T) {
	cfg := &models.AisdlcScopeConfig{SourceId: "autofix", StationId: "rfe-autofixer", Parser: parse.ParserAutofix}
	file := parse.File{
		Path: "20260418-030819/auto-fix-runs/20260418-030819.yaml", BlobID: "autofix-blob", CommitSHA: "commit",
		Body: `run_id: 20260418-030819
started: '2026-04-18T03:08:19Z'
completed: '2026-04-18T03:41:12Z'
input_count: 0
results: {passed: 0, failed: 0, errors: 0}
per_rfe: []
`,
	}
	set := parse.Parse(parse.Config{
		SourceID: cfg.SourceId, StationID: cfg.StationId, Parser: cfg.Parser,
		ProjectPath: "group/autofix", WebBase: "https://gitlab.com",
	}, []parse.File{file})
	require.Empty(t, set.FileErrors)
	require.Empty(t, set.Observations)
	d := &captureExecutionDal{}
	require.Nil(t, saveDraft(d, 987655, "group/autofix", cfg, set))
	require.Equal(t, 0, *d.execution.InputCount)
	require.Equal(t, 0, *d.execution.ResultsPassed)
	require.Equal(t, 0, *d.execution.ResultsFailed)
	require.Nil(t, d.execution.ResultsSplit)
	require.Equal(t, file.Path, d.execution.ReportFilePath)
	require.Equal(t, file.BlobID, d.execution.ReportBlobID)
	require.Contains(t, d.execution.ReportURI, "/-/blob/commit/"+file.Path)
}

// Opt-in lifecycle test against disposable MySQL/Postgres databases. In
// particular, an empty results array must not discard the batch's timing.
func TestEmptyEpicRunDatabaseLifecycle(t *testing.T) {
	for _, dialect := range []string{"mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			dsn := os.Getenv("AISDLC_TEST_" + strings.ToUpper(dialect) + "_DSN")
			if dsn == "" {
				t.Skip("set AISDLC_TEST_" + strings.ToUpper(dialect) + "_DSN to a disposable database")
			}
			var driver gorm.Dialector = mysql.Open(dsn)
			if dialect == "postgres" {
				driver = postgres.Open(dsn)
			}
			db, err := gorm.Open(driver, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })
			d := dalgorm.NewDalgorm(db)
			res := usageMigrationResources{db: d}
			for _, migration := range migrationscripts.All() {
				require.Nil(t, migration.Up(res), migration.Name())
			}
			migrations := migrationscripts.All()
			require.Nil(t, migrations[len(migrations)-1].Up(res), "migration replay")
			table := &models.AisdlcExecution{}
			for _, column := range []string{
				"started_at_raw", "completed_at_raw", "started_at", "completed_at",
				"duration_ms", "batch_size", "total", "input_count", "results_passed",
				"results_failed", "results_split", "results_blocked", "results_reclassify",
				"results_errors", "results_retried", "results_retry_successes",
				"report_uri", "report_file_path", "report_blob_id",
				"report_stage",
			} {
				require.True(t, db.Migrator().HasColumn(table, column), column)
			}

			const connectionID = uint64(987655)
			ownedTables := []dal.Tabler{
				&models.AisdlcEvidence{}, &models.AisdlcItemLink{},
				&models.AisdlcUnknown{}, &models.AisdlcTime{},
				&models.AisdlcObservation{}, &models.AisdlcWorkItem{}, table,
			}
			for _, owned := range ownedTables {
				require.Nil(t, d.Delete(owned, dal.Where("connection_id = ?", connectionID)))
			}
			t.Cleanup(func() {
				for _, owned := range ownedTables {
					_ = d.Delete(owned, dal.Where("connection_id = ?", connectionID))
				}
			})
			cfg := &models.AisdlcScopeConfig{
				TenantId: "tenant", SourceId: "epic-empty-test", StationId: "epic-decomposer",
				Parser: parse.ParserEpic,
			}
			const run = "2026-12-03T21-07-27Z"
			const project = "group/epic-empty"
			file := parse.File{
				Path:   run + "/decompose-runs/" + run + ".yaml",
				BlobID: "empty-run-blob", CommitSHA: "source-commit",
				Body: `started: '2026-12-03T21:07:27Z'
completed: '2026-12-03T21:16:50Z'
batch_size: 50
total: 0
results: []
`,
			}
			set := parse.Parse(parse.Config{
				SourceID: cfg.SourceId, StationID: cfg.StationId,
				Parser: cfg.Parser, ProjectPath: project,
			}, []parse.File{file})
			require.Empty(t, set.FileErrors)
			require.Empty(t, set.Observations)
			require.Empty(t, set.WorkItems)
			require.Len(t, set.Executions, 1)
			require.Nil(t, saveDraft(d, connectionID, project, cfg, set))
			require.Nil(t, saveDraft(d, connectionID, project, cfg, set), "replay")
			var saved models.AisdlcExecution
			require.Nil(t, d.First(&saved, dal.Where("id = ? AND connection_id = ?", set.Executions[0].ID, connectionID)))
			require.Equal(t, scopeRawParams(connectionID, project), saved.RawDataParams)
			require.Equal(t, "2026-12-03T21:07:27Z", saved.StartedAtRaw)
			require.Equal(t, "2026-12-03T21:16:50Z", saved.CompletedAtRaw)
			require.Equal(t, time.Date(2026, 12, 3, 21, 7, 27, 0, time.UTC), saved.StartedAt.UTC())
			require.Equal(t, time.Date(2026, 12, 3, 21, 16, 50, 0, time.UTC), saved.CompletedAt.UTC())
			require.EqualValues(t, 563000, *saved.DurationMs)
			require.Equal(t, 50, *saved.BatchSize)
			require.Equal(t, 0, *saved.Total)

			autofixCfg := &models.AisdlcScopeConfig{SourceId: "autofix", StationId: "rfe-autofixer", Parser: parse.ParserAutofix}
			autofixFile := parse.File{
				Path:   "20260418-030819/auto-fix-runs/20260418-030819.yaml",
				BlobID: "autofix-blob", CommitSHA: "commit",
				Body: `type: rfe
report_stage: final
run_id: 20260418-030819
started: '2026-04-18T03:08:19Z'
completed: '2026-04-18T03:41:12Z'
input_count: 1
results: {passed: 0, failed: 1, errors: 0}
per_rfe:
- id: RHAIRFE-1889
  tracker_ref: RHAIRFE-1889
  recommendation: submit
`,
			}
			autofixSet := parse.Parse(parse.Config{
				SourceID: autofixCfg.SourceId, StationID: autofixCfg.StationId,
				Parser: autofixCfg.Parser, ProjectPath: project, WebBase: "https://gitlab.com",
			}, []parse.File{autofixFile})
			require.Empty(t, autofixSet.FileErrors)
			require.Len(t, autofixSet.Observations, 1)
			require.Nil(t, saveDraft(d, connectionID, project, autofixCfg, autofixSet))
			saved = models.AisdlcExecution{}
			require.Nil(t, d.First(&saved, dal.Where("id = ? AND connection_id = ?", autofixSet.Executions[0].ID, connectionID)))
			require.Equal(t, 1, *saved.ResultsFailed)
			require.Equal(t, 0, *saved.ResultsPassed)
			require.Nil(t, saved.ResultsSplit)
			require.Equal(t, autofixFile.BlobID, saved.ReportBlobID)
			require.Equal(t, "final", saved.ReportStage)
			require.Contains(t, saved.ReportURI, "/-/blob/commit/"+autofixFile.Path)
			var item models.AisdlcObservation
			require.Nil(t, d.First(&item, dal.Where("id = ? AND connection_id = ?", autofixSet.Observations[0].ID, connectionID)))
			require.Equal(t, saved.Id, item.ExecutionId)
			require.Equal(t, "/per_rfe/0", item.FieldSelector)
			require.Equal(t, autofixFile.BlobID, item.BlobId)
		})
	}
}
