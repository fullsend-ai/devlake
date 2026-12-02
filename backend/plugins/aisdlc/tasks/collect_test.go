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
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/apache/devlake/core/errors"
	mockdal "github.com/apache/devlake/mocks/core/dal"
	mocklog "github.com/apache/devlake/mocks/core/log"
	mockplugin "github.com/apache/devlake/mocks/core/plugin"
	"github.com/apache/devlake/plugins/aisdlc/models"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestCollectUsageContinuesAfterMissingArtifact(t *testing.T) {
	file := usageTestFile(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/user":
			w.WriteHeader(http.StatusOK)
		case strings.Contains(r.URL.Path, "/repository/commits/"):
			_, _ = w.Write([]byte(`{"id":"commit"}`))
		case strings.Contains(r.URL.Path, "/repository/tree"):
			_, _ = w.Write([]byte(`[
				{"id":"missing","path":"bad/telemetry/usage.json","type":"blob","mode":"100644"},
				{"id":"valid","path":"good/telemetry/usage.json","type":"blob","mode":"100644"}
			]`))
		case strings.Contains(r.URL.Path, "bad/"):
			http.NotFound(w, r)
		default:
			_, _ = w.Write([]byte(file.Body))
		}
	}))
	defer server.Close()
	db, ctx, logger := mockdal.NewDal(t), mockplugin.NewSubTaskContext(t), mocklog.NewLogger(t)
	data := &AisdlcTaskData{
		Connection: &models.AisdlcConnection{GitlabConnectionId: 1},
		Options: &AisdlcOptions{FullName: "group/results", ScopeConfig: &models.AisdlcScopeConfig{
			UsageMode: "summary", Branch: "main",
		}},
	}
	data.Connection.ID = 7
	ctx.On("GetContext").Return(context.Background())
	ctx.On("GetDal").Return(db)
	ctx.On("GetLogger").Return(logger)
	ctx.On("GetData").Return(data)
	db.On("First", mock.AnythingOfType("*tasks.GitlabConnLookup"), mock.Anything).Run(func(args mock.Arguments) {
		*args[0].(*GitlabConnLookup) = GitlabConnLookup{Endpoint: server.URL, Token: "test"}
	}).Return(nil)
	notFound := errors.NotFound.New("not found")
	db.On("First", mock.AnythingOfType("*models.AisdlcRawFile"), mock.Anything).Return(notFound)
	db.On("IsErrorNotFound", notFound).Return(true)
	logger.On("Error", mock.Anything, mock.Anything, mock.Anything).Once()
	var raws []models.AisdlcRawFile
	db.On("CreateOrUpdate", mock.AnythingOfType("*models.AisdlcRawFile")).Run(func(args mock.Arguments) {
		raws = append(raws, *args[0].(*models.AisdlcRawFile))
	}).Return(nil)
	db.On("CreateOrUpdate", mock.MatchedBy(func(row *models.AisdlcCheckpoint) bool {
		return row.FileCount == 2 && row.DownloadFailures == 1 &&
			row.SummaryFiles == 2 && row.SummaryFailures == 1 &&
			strings.Contains(row.ErrorMessage, "404") && row.ExaminedRevision == "commit"
	})).Return(nil).Once()
	require.Nil(t, CollectFiles(ctx))
	require.Len(t, raws, 2)
	require.Empty(t, raws[0].Body)
	require.Equal(t, "missing", raws[0].BlobId)
	require.Equal(t, file.Body, raws[1].Body)
	require.Equal(t, scopeRawParams(7, "group/results"), raws[1].RawDataParams)
}

func TestCollectAllUsageDownloadsFail(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/user":
					w.WriteHeader(http.StatusOK)
				case strings.Contains(r.URL.Path, "/repository/commits/"):
					_, _ = w.Write([]byte(`{"id":"commit"}`))
				case strings.Contains(r.URL.Path, "/repository/tree"):
					_, _ = w.Write([]byte(`[
						{"id":"first","path":"one/telemetry/usage.json","type":"blob","mode":"100644"},
						{"id":"second","path":"two/telemetry/usage.json","type":"blob","mode":"100644"}
					]`))
				default:
					w.WriteHeader(status)
				}
			}))
			defer server.Close()
			db, ctx, logger := mockdal.NewDal(t), mockplugin.NewSubTaskContext(t), mocklog.NewLogger(t)
			data := &AisdlcTaskData{
				Connection: &models.AisdlcConnection{GitlabConnectionId: 1},
				Options: &AisdlcOptions{FullName: "group/results", ScopeConfig: &models.AisdlcScopeConfig{
					UsageMode: "summary", Branch: "main",
				}},
			}
			data.Connection.ID = 7
			ctx.On("GetContext").Return(context.Background())
			ctx.On("GetDal").Return(db)
			ctx.On("GetLogger").Return(logger)
			ctx.On("GetData").Return(data)
			db.On("First", mock.AnythingOfType("*tasks.GitlabConnLookup"), mock.Anything).Run(func(args mock.Arguments) {
				*args[0].(*GitlabConnLookup) = GitlabConnLookup{Endpoint: server.URL, Token: "test"}
			}).Return(nil)
			notFound := errors.NotFound.New("not found")
			db.On("First", mock.AnythingOfType("*models.AisdlcRawFile"), mock.Anything).Return(notFound)
			db.On("IsErrorNotFound", notFound).Return(true)
			logger.On("Error", mock.Anything, mock.Anything, mock.Anything).Twice()
			db.On("CreateOrUpdate", mock.MatchedBy(func(row *models.AisdlcRawFile) bool {
				return row.Body == ""
			})).Return(nil).Twice()
			db.On("CreateOrUpdate", mock.MatchedBy(func(row *models.AisdlcCheckpoint) bool {
				return row.FileCount == 2 && row.DownloadFailures == 2 &&
					row.SummaryFiles == 2 && row.SummaryFailures == 2 &&
					strings.Contains(row.ErrorMessage, strconv.Itoa(status))
			})).Return(nil).Once()
			require.Nil(t, CollectFiles(ctx))
		})
	}
}

// An interrupted first incremental sync must keep its starting run as the retry
// floor, so a run published afterwards cannot replace it.
func TestCollectIncrementalPersistsRetryFloorBeforeDownload(t *testing.T) {
	var published []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/user":
			w.WriteHeader(http.StatusOK)
		case strings.Contains(r.URL.Path, "/repository/commits/"):
			_, _ = w.Write([]byte(`{"id":"commit"}`))
		case strings.Contains(r.URL.Path, "/repository/tree"):
			switch r.URL.Query().Get("path") {
			case "RHAIRFE":
				runs := `{"path":"RHAIRFE/20261119-143311","type":"tree","mode":"040000"}`
				for _, run := range published {
					runs += `,{"path":"RHAIRFE/` + run + `","type":"tree","mode":"040000"}`
				}
				_, _ = w.Write([]byte(`[` + runs + `]`))
			case "RHAIRFE/20261119-143311":
				_, _ = w.Write([]byte(`[{"id":"first","path":"RHAIRFE/20261119-143311/RHAIRFE-1.result.md","type":"blob","mode":"100644"}]`))
			case "RHAIRFE/20261120-143311":
				_, _ = w.Write([]byte(`[{"id":"newer","path":"RHAIRFE/20261120-143311/RHAIRFE-2.result.md","type":"blob","mode":"100644"}]`))
			default:
				t.Errorf("unexpected tree traversal: %s", r.URL.RawQuery)
				_, _ = w.Write([]byte(`[]`))
			}
		default:
			_, _ = w.Write([]byte("result"))
		}
	}))
	defer server.Close()

	newContext := func(db *mockdal.Dal) *mockplugin.SubTaskContext {
		data := &AisdlcTaskData{
			Connection: &models.AisdlcConnection{GitlabConnectionId: 1},
			Options: &AisdlcOptions{FullName: "group/results", ScopeConfig: &models.AisdlcScopeConfig{
				Parser: "rfe_assess", Branch: "main", PathPrefix: "RHAIRFE", CollectionMode: "incremental",
			}},
		}
		data.Connection.ID = 7
		ctx := mockplugin.NewSubTaskContext(t)
		ctx.On("GetContext").Return(context.Background())
		ctx.On("GetDal").Return(db)
		ctx.On("GetLogger").Return(mocklog.NewLogger(t))
		ctx.On("GetData").Return(data)
		db.On("First", mock.AnythingOfType("*tasks.GitlabConnLookup"), mock.Anything).Run(func(args mock.Arguments) {
			*args[0].(*GitlabConnLookup) = GitlabConnLookup{Endpoint: server.URL, Token: "test"}
		}).Return(nil)
		return ctx
	}
	notFound := errors.NotFound.New("not found")

	// First sync: the raw-file write fails after the retry floor was stored.
	db := mockdal.NewDal(t)
	var saved *models.AisdlcCheckpoint
	db.On("First", mock.AnythingOfType("*models.AisdlcCheckpoint"), mock.Anything).Return(notFound)
	db.On("First", mock.AnythingOfType("*models.AisdlcRawFile"), mock.Anything).Return(notFound)
	db.On("IsErrorNotFound", notFound).Return(true)
	db.On("CreateOrUpdate", mock.AnythingOfType("*models.AisdlcCheckpoint")).Run(func(args mock.Arguments) {
		saved = args[0].(*models.AisdlcCheckpoint)
	}).Return(nil).Once()
	db.On("CreateOrUpdate", mock.AnythingOfType("*models.AisdlcRawFile")).Return(errors.Default.New("db down")).Once()
	require.NotNil(t, CollectFiles(newContext(db)))
	require.NotNil(t, saved)
	require.Equal(t, "20261119-143311", saved.PendingRun)
	require.Empty(t, saved.RunWatermark)
	require.Equal(t, models.CollectionModeIncremental, saved.CollectionMode)
	require.Equal(t, "RHAIRFE", saved.PathPrefix)
	require.Equal(t, "main", saved.Branch)

	// A newer run is published; the retry still starts from the original run.
	published = []string{"20261120-143311"}
	db = mockdal.NewDal(t)
	db.On("First", mock.AnythingOfType("*models.AisdlcCheckpoint"), mock.Anything).Run(func(args mock.Arguments) {
		*args[0].(*models.AisdlcCheckpoint) = *saved
	}).Return(nil)
	db.On("First", mock.AnythingOfType("*models.AisdlcRawFile"), mock.Anything).Return(notFound)
	db.On("IsErrorNotFound", notFound).Return(true)
	db.On("CreateOrUpdate", mock.AnythingOfType("*models.AisdlcRawFile")).Return(nil).Twice()
	db.On("CreateOrUpdate", mock.MatchedBy(func(row *models.AisdlcCheckpoint) bool {
		return row.FileCount == 2 && row.PendingRun == "20261119-143311" && row.RunWatermark == ""
	})).Return(nil).Once()
	require.Nil(t, CollectFiles(newContext(db)))
}

func TestCollectIncrementalOnlyDownloadsSelectedRuns(t *testing.T) {
	for _, tt := range []struct {
		name          string
		prior         *models.AisdlcCheckpoint
		wantDownloads int
		wantPending   string
	}{
		{"first sync seeds newest", nil, 1, "20261120-143311"},
		// The pending run must stay at the original retry floor until a clean
		// sync advances the watermark, so a repeated failure still retries it.
		{"failed first sync retries original run", &models.AisdlcCheckpoint{
			CollectionMode: "incremental", Branch: "main", PendingRun: "20261119-143311",
		}, 2, "20261119-143311"},
		{"next sync includes watermark and newer", &models.AisdlcCheckpoint{
			CollectionMode: "incremental", Branch: "main", RunWatermark: "20261119-143311",
		}, 2, "20261120-143311"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var downloads []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/user":
					w.WriteHeader(http.StatusOK)
				case strings.Contains(r.URL.Path, "/repository/commits/"):
					_, _ = w.Write([]byte(`{"id":"commit"}`))
				case strings.Contains(r.URL.Path, "/repository/tree"):
					switch r.URL.Query().Get("path") {
					case "":
						_, _ = w.Write([]byte(`[{"path":"RHAIRFE","type":"tree","mode":"040000"}]`))
					case "RHAIRFE":
						_, _ = w.Write([]byte(`[
							{"path":"RHAIRFE/20261118-143311","type":"tree","mode":"040000"},
							{"path":"RHAIRFE/20261119-143311","type":"tree","mode":"040000"},
							{"path":"RHAIRFE/20261120-143311","type":"tree","mode":"040000"}
						]`))
					case "RHAIRFE/20261119-143311":
						_, _ = w.Write([]byte(`[{"id":"middle","path":"RHAIRFE/20261119-143311/RHAIRFE-2.result.md","type":"blob","mode":"100644"}]`))
					case "RHAIRFE/20261120-143311":
						_, _ = w.Write([]byte(`[{"id":"new","path":"RHAIRFE/20261120-143311/RHAIRFE-3.result.md","type":"blob","mode":"100644"}]`))
					default:
						t.Errorf("unexpected tree traversal: %s", r.URL.RawQuery)
						_, _ = w.Write([]byte(`[]`))
					}
				default:
					downloads = append(downloads, r.URL.Path)
					_, _ = w.Write([]byte("result"))
				}
			}))
			defer server.Close()

			db, ctx := mockdal.NewDal(t), mockplugin.NewSubTaskContext(t)
			data := &AisdlcTaskData{
				Connection: &models.AisdlcConnection{GitlabConnectionId: 1},
				Options: &AisdlcOptions{FullName: "group/results", ScopeConfig: &models.AisdlcScopeConfig{
					Parser: "rfe_assess", Branch: "main", CollectionMode: "incremental",
				}},
			}
			data.Connection.ID = 7
			ctx.On("GetContext").Return(context.Background())
			ctx.On("GetDal").Return(db)
			ctx.On("GetLogger").Return(mocklog.NewLogger(t))
			ctx.On("GetData").Return(data)
			db.On("First", mock.AnythingOfType("*tasks.GitlabConnLookup"), mock.Anything).Run(func(args mock.Arguments) {
				*args[0].(*GitlabConnLookup) = GitlabConnLookup{Endpoint: server.URL, Token: "test"}
			}).Return(nil)
			notFound := errors.NotFound.New("not found")
			checkpointCall := db.On("First", mock.AnythingOfType("*models.AisdlcCheckpoint"), mock.Anything)
			if tt.prior != nil {
				checkpointCall.Run(func(args mock.Arguments) {
					*args[0].(*models.AisdlcCheckpoint) = *tt.prior
				}).Return(nil)
			} else {
				checkpointCall.Return(notFound)
			}
			db.On("First", mock.AnythingOfType("*models.AisdlcRawFile"), mock.Anything).Return(notFound)
			db.On("IsErrorNotFound", notFound).Return(true)
			db.On("CreateOrUpdate", mock.AnythingOfType("*models.AisdlcRawFile")).Return(nil).Times(tt.wantDownloads)
			if tt.prior == nil {
				// A first selection persists its retry floor before downloading.
				db.On("CreateOrUpdate", mock.MatchedBy(func(row *models.AisdlcCheckpoint) bool {
					return row.FileCount == 0 && row.RunWatermark == "" && row.PendingRun == tt.wantPending
				})).Return(nil).Once()
			}
			db.On("CreateOrUpdate", mock.MatchedBy(func(row *models.AisdlcCheckpoint) bool {
				return row.FileCount == tt.wantDownloads && row.RunWatermark == func() string {
					if tt.prior != nil {
						return tt.prior.RunWatermark
					}
					return ""
				}() && row.PendingRun == tt.wantPending
			})).Return(nil).Once()

			require.Nil(t, CollectFiles(ctx))
			require.Len(t, downloads, tt.wantDownloads)
			for _, path := range downloads {
				require.NotContains(t, path, "20261118-143311")
			}
		})
	}
}

func TestCollectIncrementalChangingRunStyleReseedsAtNewestMatchingRun(t *testing.T) {
	var downloads []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/user":
			w.WriteHeader(http.StatusOK)
		case strings.Contains(r.URL.Path, "/repository/commits/"):
			_, _ = w.Write([]byte(`{"id":"commit"}`))
		case strings.Contains(r.URL.Path, "/repository/tree"):
			switch r.URL.Query().Get("path") {
			case "RHAISTRAT":
				_, _ = w.Write([]byte(`[
					{"path":"RHAISTRAT/20261029-163129","type":"tree"},
					{"path":"RHAISTRAT/run-gitlab-job-9","type":"tree"},
					{"path":"RHAISTRAT/run-gitlab-job-10","type":"tree"}
				]`))
			case "RHAISTRAT/run-gitlab-job-10":
				_, _ = w.Write([]byte(`[{"id":"new","path":"RHAISTRAT/run-gitlab-job-10/pipeline-data.json","type":"blob"}]`))
			default:
				t.Errorf("unexpected run traversal: %s", r.URL.RawQuery)
				_, _ = w.Write([]byte(`[]`))
			}
		default:
			downloads = append(downloads, r.URL.Path)
			_, _ = w.Write([]byte(`{"strategies":[]}`))
		}
	}))
	defer server.Close()

	db, ctx := mockdal.NewDal(t), mockplugin.NewSubTaskContext(t)
	data := &AisdlcTaskData{
		Connection: &models.AisdlcConnection{GitlabConnectionId: 1},
		Options: &AisdlcOptions{FullName: "group/results", ScopeConfig: &models.AisdlcScopeConfig{
			Parser: "strat_pipeline", Branch: "main", PathPrefix: "RHAISTRAT",
			CollectionMode: models.CollectionModeIncremental, RunStyle: models.RunStyleJob,
		}},
	}
	data.Connection.ID = 7
	ctx.On("GetContext").Return(context.Background())
	ctx.On("GetDal").Return(db)
	ctx.On("GetLogger").Return(mocklog.NewLogger(t))
	ctx.On("GetData").Return(data)
	db.On("First", mock.AnythingOfType("*tasks.GitlabConnLookup"), mock.Anything).Run(func(args mock.Arguments) {
		*args[0].(*GitlabConnLookup) = GitlabConnLookup{Endpoint: server.URL, Token: "test"}
	}).Return(nil)
	db.On("First", mock.AnythingOfType("*models.AisdlcCheckpoint"), mock.Anything).Run(func(args mock.Arguments) {
		*args[0].(*models.AisdlcCheckpoint) = models.AisdlcCheckpoint{
			CollectionMode: models.CollectionModeIncremental, Branch: "main", PathPrefix: "RHAISTRAT",
			RunStyle: models.RunStyleTimestamp, RunWatermark: "20261029-163129",
		}
	}).Return(nil)
	notFound := errors.NotFound.New("not found")
	db.On("First", mock.AnythingOfType("*models.AisdlcRawFile"), mock.Anything).Return(notFound)
	db.On("IsErrorNotFound", notFound).Return(true)
	db.On("CreateOrUpdate", mock.MatchedBy(func(row *models.AisdlcCheckpoint) bool {
		return row.FileCount == 0 && row.PendingRun == "run-gitlab-job-10" &&
			row.RunWatermark == "" && row.RunStyle == models.RunStyleJob
	})).Return(nil).Once()
	db.On("CreateOrUpdate", mock.AnythingOfType("*models.AisdlcRawFile")).Return(nil).Once()
	db.On("CreateOrUpdate", mock.MatchedBy(func(row *models.AisdlcCheckpoint) bool {
		return row.FileCount == 1 && row.PendingRun == "run-gitlab-job-10" &&
			row.RunWatermark == "" && row.RunStyle == models.RunStyleJob
	})).Return(nil).Once()

	require.Nil(t, CollectFiles(ctx))
	require.Len(t, downloads, 1)
	require.Contains(t, downloads[0], "run-gitlab-job-10")
}
