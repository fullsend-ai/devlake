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
	"reflect"
	"testing"

	"github.com/stretchr/testify/mock"

	"github.com/apache/devlake/core/dal"
	"github.com/apache/devlake/core/errors"
	mockdal "github.com/apache/devlake/mocks/core/dal"
)

func TestParseFullName(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantOwner string
		wantRepo  string
		wantErr   bool
	}{
		{"standard github format", "ansible/ansible-ui", "ansible", "ansible-ui", false},
		{"org with hyphens", "konflux-ci/build-service", "konflux-ci", "build-service", false},
		{"simple names", "owner/repo", "owner", "repo", false},
		{"empty string", "", "", "", true},
		{"no slash", "noslash", "", "", true},
		{"too many slashes", "a/b/c", "", "", true},
		{"only slash", "/", "", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			owner, repo, err := ParseFullName(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("ParseFullName(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
				return
			}
			if owner != tt.wantOwner {
				t.Errorf("ParseFullName(%q) owner = %q, want %q", tt.input, owner, tt.wantOwner)
			}
			if repo != tt.wantRepo {
				t.Errorf("ParseFullName(%q) repo = %q, want %q", tt.input, repo, tt.wantRepo)
			}
		})
	}
}

// deletedIDBatches returns the id lists passed to each Delete("id IN (?)", ...)
// call, in call order.
func deletedIDBatches(t *testing.T, mockDal *mockdal.Dal) [][]uint64 {
	t.Helper()
	var batches [][]uint64
	for _, call := range mockDal.Calls {
		if call.Method != "Delete" || len(call.Arguments) < 2 {
			continue
		}
		clauses, ok := call.Arguments.Get(1).([]dal.Clause)
		if !ok {
			continue
		}
		for _, clause := range clauses {
			if clause.Type != dal.WhereClause {
				continue
			}
			data, ok := clause.Data.(dal.DalClause)
			if !ok || data.Expr != "id IN (?)" || len(data.Params) != 1 {
				continue
			}
			ids, ok := data.Params[0].([]uint64)
			if !ok {
				t.Fatalf("delete clause params type = %T, want []uint64", data.Params[0])
			}
			batches = append(batches, ids)
		}
	}
	return batches
}

func TestDeleteConvertedRaw_EmptyIDs(t *testing.T) {
	mockCtx, mockDal, _ := setupCodecovMocks(t)

	if err := deleteConvertedRaw(mockCtx, RAW_COMMIT_COVERAGES_TABLE, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	mockDal.AssertNotCalled(t, "Delete", mock.Anything, mock.Anything)
}

func TestDeleteConvertedRaw_NoTable(t *testing.T) {
	mockCtx, mockDal, _ := setupCodecovMocks(t)
	mockDal.On("HasTable", "_raw_codecov_api_commit_coverages").Return(false)

	if err := deleteConvertedRaw(mockCtx, RAW_COMMIT_COVERAGES_TABLE, []uint64{1, 2}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	mockDal.AssertNotCalled(t, "Delete", mock.Anything, mock.Anything)
}

func TestDeleteConvertedRaw_DeletesScannedIDs(t *testing.T) {
	mockCtx, mockDal, _ := setupCodecovMocks(t)
	mockDal.On("HasTable", "_raw_codecov_api_commit_coverages").Return(true)
	mockDal.On("Delete", mock.Anything, mock.Anything).Return(nil).Once()

	if err := deleteConvertedRaw(mockCtx, RAW_COMMIT_COVERAGES_TABLE, []uint64{7, 8}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	batches := deletedIDBatches(t, mockDal)
	if !reflect.DeepEqual(batches, [][]uint64{{7, 8}}) {
		t.Fatalf("deleted id batches = %v, want [[7 8]]", batches)
	}
}

func TestDeleteConvertedRaw_BatchesIDs(t *testing.T) {
	mockCtx, mockDal, _ := setupCodecovMocks(t)
	mockDal.On("HasTable", "_raw_codecov_api_commit_coverages").Return(true)
	mockDal.On("Delete", mock.Anything, mock.Anything).Return(nil).Times(2)

	ids := make([]uint64, rawCleanupBatchSize+2)
	for i := range ids {
		ids[i] = uint64(i + 1)
	}
	if err := deleteConvertedRaw(mockCtx, RAW_COMMIT_COVERAGES_TABLE, ids); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	batches := deletedIDBatches(t, mockDal)
	if len(batches) != 2 {
		t.Fatalf("delete calls = %d, want 2", len(batches))
	}
	if len(batches[0]) != rawCleanupBatchSize || len(batches[1]) != 2 {
		t.Fatalf("batch sizes = %d,%d, want %d,2", len(batches[0]), len(batches[1]), rawCleanupBatchSize)
	}
}

func TestDeleteConvertedRaw_DeleteError(t *testing.T) {
	mockCtx, mockDal, _ := setupCodecovMocks(t)
	mockDal.On("HasTable", "_raw_codecov_api_commit_coverages").Return(true)
	mockDal.On("Delete", mock.Anything, mock.Anything).Return(errors.Default.New("delete failed"))

	if err := deleteConvertedRaw(mockCtx, RAW_COMMIT_COVERAGES_TABLE, []uint64{1}); err == nil {
		t.Fatal("expected error, got nil")
	}
}
