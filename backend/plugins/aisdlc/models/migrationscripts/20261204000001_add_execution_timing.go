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

package migrationscripts

import (
	"time"

	"github.com/apache/devlake/core/context"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/migrationhelper"
)

// Frozen snapshot of batch-level columns. Other stations' executions leave
// these fields NULL; run timing must not require a Strategy observation.
type aisdlcExecutionTiming20261204 struct {
	Id             string `gorm:"primaryKey;type:varchar(64)"`
	ConnectionId   uint64 `gorm:"primaryKey"`
	StartedAtRaw   string `gorm:"type:varchar(64)"`
	CompletedAtRaw string `gorm:"type:varchar(64)"`
	StartedAt      *time.Time
	CompletedAt    *time.Time
	DurationMs     *int64
	BatchSize      *int
	Total          *int
}

func (aisdlcExecutionTiming20261204) TableName() string { return "_tool_aisdlc_executions" }

type addExecutionTiming struct{}

var _ plugin.MigrationScript = (*addExecutionTiming)(nil)

func (*addExecutionTiming) Up(res context.BasicRes) errors.Error {
	return migrationhelper.AutoMigrateTables(res, &aisdlcExecutionTiming20261204{})
}

func (*addExecutionTiming) Version() uint64 { return 20261204000001 }
func (*addExecutionTiming) Name() string    { return "aisdlc execution timing and batch totals" }
