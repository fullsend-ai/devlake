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
	"github.com/apache/devlake/core/context"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/plugin"
	"github.com/apache/devlake/helpers/migrationhelper"
)

type aisdlcScopeConfigCollection20261130 struct {
	ID             uint64 `gorm:"primaryKey"`
	CollectionMode string `gorm:"type:varchar(32)"`
}

func (aisdlcScopeConfigCollection20261130) TableName() string {
	return "_tool_aisdlc_scope_configs"
}

type aisdlcCheckpointCollection20261130 struct {
	Id             string `gorm:"primaryKey;type:varchar(64)"`
	ConnectionId   uint64 `gorm:"primaryKey"`
	PathPrefix     string `gorm:"type:varchar(1024)"`
	CollectionMode string `gorm:"type:varchar(32)"`
	RunWatermark   string `gorm:"type:varchar(64)"`
	PendingRun     string `gorm:"type:varchar(64)"`
}

func (aisdlcCheckpointCollection20261130) TableName() string {
	return "_tool_aisdlc_checkpoints"
}

type addIncrementalCollection struct{}

var _ plugin.MigrationScript = (*addIncrementalCollection)(nil)

func (*addIncrementalCollection) Up(res context.BasicRes) errors.Error {
	return migrationhelper.AutoMigrateTables(res,
		&aisdlcScopeConfigCollection20261130{},
		&aisdlcCheckpointCollection20261130{},
	)
}

func (*addIncrementalCollection) Version() uint64 { return 20261130000001 }
func (*addIncrementalCollection) Name() string    { return "aisdlc incremental collection" }
