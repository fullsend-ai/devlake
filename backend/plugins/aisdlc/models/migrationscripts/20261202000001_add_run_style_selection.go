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

type aisdlcScopeConfigRunStyle20261202 struct {
	ID       uint64 `gorm:"primaryKey"`
	RunStyle string `gorm:"type:varchar(32)"`
}

func (aisdlcScopeConfigRunStyle20261202) TableName() string {
	return "_tool_aisdlc_scope_configs"
}

type aisdlcCheckpointRunStyle20261202 struct {
	Id           string `gorm:"primaryKey;type:varchar(64)"`
	ConnectionId uint64 `gorm:"primaryKey"`
	RunStyle     string `gorm:"type:varchar(32)"`
}

func (aisdlcCheckpointRunStyle20261202) TableName() string {
	return "_tool_aisdlc_checkpoints"
}

type addRunStyleSelection struct{}

var _ plugin.MigrationScript = (*addRunStyleSelection)(nil)

func (*addRunStyleSelection) Up(res context.BasicRes) errors.Error {
	return migrationhelper.AutoMigrateTables(res,
		&aisdlcScopeConfigRunStyle20261202{},
		&aisdlcCheckpointRunStyle20261202{},
	)
}

func (*addRunStyleSelection) Version() uint64 { return 20261202000001 }
func (*addRunStyleSelection) Name() string    { return "aisdlc run style selection" }
