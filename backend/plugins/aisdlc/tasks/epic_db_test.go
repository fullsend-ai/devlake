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
				"duration_ms", "batch_size", "total",
			} {
				require.True(t, db.Migrator().HasColumn(table, column), column)
			}

			const connectionID = uint64(987655)
			require.Nil(t, d.Delete(table, dal.Where("connection_id = ?", connectionID)))
			t.Cleanup(func() {
				_ = d.Delete(table, dal.Where("connection_id = ?", connectionID))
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
		})
	}
}
