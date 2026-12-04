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

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	"github.com/apache/devlake/core/plugin"
	helper "github.com/apache/devlake/helpers/pluginhelper/api"
)

// ParseFullName splits a "owner/repo" string into its components.
func ParseFullName(fullName string) (owner, repo string, err errors.Error) {
	parts := strings.Split(fullName, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", errors.BadInput.New("invalid fullName format, expected 'owner/repo'")
	}
	return parts[0], parts[1], nil
}

// RepoAPIPrefix builds the Codecov API v2 path prefix for a repo:
//
//	api/v2/{service}/{owner}/repos/{repo}
func RepoAPIPrefix(service, owner, repo string) string {
	return fmt.Sprintf("api/v2/%s/%s/repos/%s", service, owner, repo)
}

// rawCleanupBatchSize bounds how many row IDs go into a single DELETE so the
// query stays within MySQL and Postgres parameter limits.
const rawCleanupBatchSize = 500

// deleteConvertedRaw removes the raw rows consumed by a completed conversion.
// Only IDs that the extractor actually scanned are deleted, so rows inserted by
// a concurrent sync for the same repository are left for that sync to convert.
// Callers leave out rows that still need a later pass, such as coverage rows
// whose comparison has not been collected yet.
func deleteConvertedRaw(taskCtx plugin.SubTaskContext, rawTable string, ids []uint64) errors.Error {
	if len(ids) == 0 {
		return nil
	}
	table := "_raw_" + rawTable
	db := taskCtx.GetDal()
	if !db.HasTable(table) {
		return nil
	}
	for start := 0; start < len(ids); start += rawCleanupBatchSize {
		end := start + rawCleanupBatchSize
		if end > len(ids) {
			end = len(ids)
		}
		err := db.Delete(&helper.RawData{}, dal.From(table), dal.Where("id IN (?)", ids[start:end]))
		if err != nil {
			return errors.Default.Wrap(err, "failed to delete converted raw rows from "+table)
		}
	}
	taskCtx.GetLogger().Info("deleted %d converted raw rows from %s", len(ids), table)
	return nil
}
