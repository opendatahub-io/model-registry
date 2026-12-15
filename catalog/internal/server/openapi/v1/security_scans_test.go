package v1

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"

	"github.com/kubeflow/hub/catalog/internal/catalog"
	"github.com/kubeflow/hub/catalog/internal/catalog/modelcatalog"
	"github.com/kubeflow/hub/catalog/internal/catalog/modelcatalog/models"
	modelservice "github.com/kubeflow/hub/catalog/internal/catalog/modelcatalog/service"
	dbservice "github.com/kubeflow/hub/catalog/internal/db/service"
	v1alpha1 "github.com/kubeflow/hub/catalog/internal/server/openapi/v1alpha1"
	"github.com/kubeflow/hub/catalog/internal/testhelpers"
	model "github.com/kubeflow/hub/catalog/pkg/openapi"
	mrmodels "github.com/kubeflow/hub/internal/platform/db/entity"
	"github.com/kubeflow/hub/internal/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	os.Exit(testutils.TestMainPostgresHelper(m))
}

// Exercise the HTTP route through the real database so filtering must happen
// before pagination, and stored scan properties become the public scan response.
func TestSecurityScansEndpoint(t *testing.T) {
	db, cleanup := testutils.SetupPostgresWithMigrations(t, testhelpers.MustDatastoreSpec(t))
	t.Cleanup(cleanup)
	modelTypeID := testhelpers.GetCatalogModelTypeIDForDBTest(t, db)
	metricsTypeID := testhelpers.GetCatalogMetricsArtifactTypeIDForDBTest(t, db)
	modelArtifactTypeID := testhelpers.GetCatalogModelArtifactTypeIDForDBTest(t, db)
	modelRepo := modelservice.NewCatalogModelRepository(db, modelTypeID)
	metricsRepo := modelservice.NewCatalogMetricsArtifactRepository(db, metricsTypeID)
	artifactRepo := dbservice.NewCatalogArtifactRepository(db, map[string]int32{
		dbservice.CatalogMetricsArtifactTypeName: metricsTypeID,
		dbservice.CatalogModelArtifactTypeName:   modelArtifactTypeID,
	})
	modelArtifactRepo := modelservice.NewCatalogModelArtifactRepository(db, modelArtifactTypeID)

	// Include the same name in another source to catch cross-source leakage.
	for _, sourceID := range []string{"scan-source", "other-source"} {
		for _, name := range []string{"simple-model", "org/nested-model", "legacy-model"} {
			parent, err := modelRepo.Save(&models.CatalogModelImpl{
				Attributes: &models.CatalogModelAttributes{Name: new(sourceID + ":" + name)},
				Properties: &[]mrmodels.Properties{{Name: "source_id", StringValue: &sourceID}},
			})
			require.NoError(t, err)
			// Other metrics must neither leak into the response nor consume page slots.
			for _, metricsType := range []models.MetricsType{
				models.MetricsTypePerformance, models.MetricsTypeAccuracy,
				models.MetricsTypeSecurityMetrics, models.MetricsTypeEvaluation,
			} {
				_, err := metricsRepo.Save(&models.CatalogMetricsArtifactImpl{
					Attributes: &models.CatalogMetricsArtifactAttributes{
						Name: new(sourceID + ":" + name + ":" + string(metricsType)), MetricsType: metricsType,
					},
				}, parent.GetID())
				require.NoError(t, err)
			}
			_, err = modelArtifactRepo.Save(&models.CatalogModelArtifactImpl{
				Attributes: &models.CatalogModelArtifactAttributes{
					Name: new(sourceID + ":" + name + ":model"), URI: new("oci://example/model"),
				},
			}, parent.GetID())
			require.NoError(t, err)
			if name == "legacy-model" {
				continue
			}
			for _, variant := range []string{"amd64", "arm64"} {
				_, err := metricsRepo.Save(&models.CatalogMetricsArtifactImpl{
					Attributes: &models.CatalogMetricsArtifactAttributes{
						Name: new(sourceID + ":" + name + ":" + variant), MetricsType: models.MetricsTypeSecurityScanReports,
					},
					CustomProperties: &[]mrmodels.Properties{
						{Name: "scanner", StringValue: new("clairscan")},
						{Name: "variant", StringValue: &variant},
						{Name: "status", StringValue: new("completed")},
						{Name: "scanned_at", StringValue: new("2026-12-03T12:34:56Z")},
						{Name: "summary", StringValue: new("Scan complete")},
						{Name: "subject.kind", StringValue: new("artifact")},
						{Name: "subject.id", StringValue: new("sha256:" + variant)},
						{Name: "subject.label", StringValue: new("ModelCar")},
						{Name: "schema_version", IntValue: new(int32(1))},
						{Name: "metrics", ByteValue: new([]byte(`[{"label":"critical","value":1,"lower_is_better":true,"key":"critical","numeric_value":1,"numeric_total":10},{"label":"score","value":0.5,"lower_is_better":false},{"label":"unknown","value":0,"lower_is_better":null},{"label":"packages","value":"23","lower_is_better":null},{"label":"large","value":9007199254740993,"lower_is_better":true},{"label":"negative","value":-2,"lower_is_better":null},{"label":"decimal","value":0.125,"lower_is_better":null},{"label":"exponent","value":1e10,"lower_is_better":null},{"label":"empty","value":"","lower_is_better":null}]`))},
					},
				}, parent.GetID())
				require.NoError(t, err)
			}
		}
	}

	provider := modelcatalog.NewDBCatalog(modelcatalog.Services{
		CatalogModelRepository: modelRepo, CatalogArtifactRepository: artifactRepo,
	}, nil)
	service := NewModelCatalogServiceAPIService(provider, catalog.NewSourceCollection(), nil, nil, catalog.NewLabelCollection(), nil)
	router := NewRouter(NewModelCatalogServiceAPIController(service))
	get := func(t *testing.T, name, query string) (int, []byte) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/model_catalog/v1/sources/scan-source/models/"+name+"/artifacts/security_scans"+query, nil)
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		return resp.Code, resp.Body.Bytes()
	}

	t.Run("artifact listing excludes scans before pagination", func(t *testing.T) {
		alphaService := v1alpha1.NewModelCatalogServiceAPIService(provider, catalog.NewSourceCollection(), nil, nil, catalog.NewLabelCollection(), nil)
		alphaRouter := v1alpha1.NewRouter(v1alpha1.NewModelCatalogServiceAPIController(alphaService))
		for version, router := range map[string]http.Handler{"v1": router, "v1alpha1": alphaRouter} {
			t.Run(version, func(t *testing.T) {
				for _, tc := range []struct {
					name  string
					query string
					want  []string
				}{
					{"all artifacts", "", []string{"model-artifact", "performance-metrics", "accuracy-metrics", "security-metrics", "evaluation-metrics"}},
					{"model artifacts", "&artifactType=model-artifact", []string{"model-artifact"}},
					{"metrics artifacts", "&artifactType=metrics-artifact", []string{"performance-metrics", "accuracy-metrics", "security-metrics", "evaluation-metrics"}},
					{"explicit scan filter", "&filterQuery=" + url.QueryEscape("metricsType.string_value = 'security-scan-reports'"), []string{}},
					{"OR filter cannot include scans", "&filterQuery=" + url.QueryEscape("metricsType.string_value = 'security-scan-reports' OR metricsType.string_value = 'accuracy-metrics'"), []string{"accuracy-metrics"}},
				} {
					t.Run(tc.name, func(t *testing.T) {
						got := []string{}
						nextPageToken := ""
						for page := 0; ; page++ {
							require.Less(t, page, 10, "pagination must terminate")
							req := httptest.NewRequest(http.MethodGet, "/api/model_catalog/"+version+"/sources/scan-source/models/simple-model/artifacts?pageSize=2&orderBy=NAME&sortOrder=ASC"+tc.query+"&nextPageToken="+url.QueryEscape(nextPageToken), nil)
							resp := httptest.NewRecorder()
							router.ServeHTTP(resp, req)
							require.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body.String())
							var result model.CatalogArtifactList
							require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &result))
							require.Len(t, result.Items, min(2, max(0, len(tc.want)-len(got))))
							assert.Equal(t, int32(len(result.Items)), result.Size)
							for _, artifact := range result.Items {
								if artifact.CatalogModelArtifact != nil {
									got = append(got, "model-artifact")
								} else {
									require.NotNil(t, artifact.CatalogMetricsArtifact)
									got = append(got, artifact.CatalogMetricsArtifact.MetricsType)
								}
							}
							nextPageToken = result.NextPageToken
							if nextPageToken == "" {
								break
							}
						}
						assert.ElementsMatch(t, tc.want, got)
					})
				}
			})
		}
	})

	for _, name := range []string{"simple-model", "org/nested-model", "org%2Fnested-model"} {
		t.Run(name, func(t *testing.T) {
			status, body := get(t, name, "?pageSize=1&orderBy=NAME&sortOrder=ASC")
			require.Equal(t, http.StatusOK, status, "%s", body)
			var page struct {
				Items         []map[string]any `json:"items"`
				PageSize      int32            `json:"pageSize"`
				Size          int32            `json:"size"`
				NextPageToken string           `json:"nextPageToken"`
			}
			require.NoError(t, json.Unmarshal(body, &page))
			require.Len(t, page.Items, 1)
			assert.Equal(t, int32(1), page.PageSize)
			assert.Equal(t, int32(1), page.Size)
			require.NotEmpty(t, page.NextPageToken)
			scanJSON, err := json.Marshal(page.Items[0])
			require.NoError(t, err)
			assert.JSONEq(t, `{
                "scanner":"clairscan", "variant":"amd64", "status":"completed",
                "scanned_at":"2026-12-03T12:34:56Z", "summary":"Scan complete",
                "subject":{"kind":"artifact","id":"sha256:amd64","label":"ModelCar"},
                "metrics":[
                    {"label":"critical","value":"1","lower_is_better":true,"key":"critical","numeric_value":1,"numeric_total":10},
                    {"label":"score","value":"0.5","lower_is_better":false},
                    {"label":"unknown","value":"0","lower_is_better":null},
                    {"label":"packages","value":"23","lower_is_better":null},
                    {"label":"large","value":"9007199254740993","lower_is_better":true},
                    {"label":"negative","value":"-2","lower_is_better":null},
                    {"label":"decimal","value":"0.125","lower_is_better":null},
                    {"label":"exponent","value":"1e10","lower_is_better":null},
                    {"label":"empty","value":"","lower_is_better":null}
                ]
            }`, string(scanJSON))

			status, body = get(t, name, "?pageSize=1&orderBy=NAME&sortOrder=ASC&nextPageToken="+url.QueryEscape(page.NextPageToken))
			require.Equal(t, http.StatusOK, status, "%s", body)
			require.NoError(t, json.Unmarshal(body, &page))
			require.Len(t, page.Items, 1)
			assert.Empty(t, page.NextPageToken)
			assert.Equal(t, "arm64", page.Items[0]["variant"])
		})
	}

	t.Run("no scan report returns an empty array", func(t *testing.T) {
		status, body := get(t, "legacy-model", "")
		require.Equal(t, http.StatusOK, status, "%s", body)
		var result map[string]any
		require.NoError(t, json.Unmarshal(body, &result))
		assert.Equal(t, []any{}, result["items"])
		assert.Equal(t, float64(0), result["size"])
	})

	t.Run("user filter cannot override scan type", func(t *testing.T) {
		query := "?filterQuery=" + url.QueryEscape("metricsType.string_value = 'performance-metrics' OR variant.string_value = 'arm64'")
		status, body := get(t, "simple-model", query)
		require.Equal(t, http.StatusOK, status, "%s", body)
		var page struct {
			Items         []map[string]any `json:"items"`
			PageSize      int32            `json:"pageSize"`
			Size          int32            `json:"size"`
			NextPageToken string           `json:"nextPageToken"`
		}
		require.NoError(t, json.Unmarshal(body, &page))
		require.Len(t, page.Items, 1)
		assert.Equal(t, "arm64", page.Items[0]["variant"])
	})

	t.Run("filter comment cannot remove scan type before pagination", func(t *testing.T) {
		nextPageToken := ""
		variants := []string{}
		for page := 0; ; page++ {
			require.Less(t, page, 3, "pagination must terminate")
			query := "?pageSize=1&orderBy=NAME&sortOrder=ASC&filterQuery=" + url.QueryEscape("name LIKE '%' -- comment") + "&nextPageToken=" + url.QueryEscape(nextPageToken)
			status, body := get(t, "simple-model", query)
			require.Equal(t, http.StatusOK, status, "%s", body)
			var result model.SecurityScanList
			require.NoError(t, json.Unmarshal(body, &result))
			require.Len(t, result.Items, 1)
			assert.Equal(t, int32(1), result.Size)
			variants = append(variants, result.Items[0].GetVariant())
			nextPageToken = result.NextPageToken
			if nextPageToken == "" {
				break
			}
		}
		assert.Equal(t, []string{"amd64", "arm64"}, variants)
	})

	for _, query := range []string{"?pageSize=invalid", "?pageSize=-1", "?nextPageToken=invalid", "?filterQuery=invalid%20syntax", "?filterQuery=" + url.QueryEscape("name LIKE '%' ) OR (name LIKE '%' ) --")} {
		t.Run(query, func(t *testing.T) {
			status, body := get(t, "simple-model", query)
			assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		})
	}
}

func TestSecurityScanResponseWithoutMetrics(t *testing.T) {
	scan, err := securityScanResponse(&model.CatalogMetricsArtifact{
		MetricsType: string(models.MetricsTypeSecurityScanReports),
		CustomProperties: map[string]model.MetadataValue{
			"scanner": {MetadataStringValue: &model.MetadataStringValue{StringValue: "clairscan"}},
			"status":  {MetadataStringValue: &model.MetadataStringValue{StringValue: "pending"}},
		},
	})
	require.NoError(t, err)
	data, err := json.Marshal(scan)
	require.NoError(t, err)
	assert.JSONEq(t, `{
        "scanner":"clairscan", "status":"pending", "summary":"",
        "subject":{"id":"","kind":"","label":""},
        "metrics":[], "variant":null, "scanned_at":null
    }`, string(data))
}

func TestSecurityScanResponseRejectsOtherArtifactTypes(t *testing.T) {
	_, err := securityScanResponse(nil)
	require.Error(t, err)
	for _, metricsType := range []string{"", "performance-metrics", "accuracy-metrics", "security-metrics", "evaluation-metrics"} {
		t.Run(metricsType, func(t *testing.T) {
			_, err := securityScanResponse(&model.CatalogMetricsArtifact{MetricsType: metricsType})
			require.Error(t, err)
		})
	}
}

func TestSecurityScanResponseRejectsMalformedMetrics(t *testing.T) {
	for _, tc := range []struct {
		name    string
		encoded string
	}{
		{"invalid base64", "!"},
		{"invalid JSON", base64.StdEncoding.EncodeToString([]byte(`[{`))},
		{"invalid metric value", base64.StdEncoding.EncodeToString([]byte(`[{"label":"bad","value":{}}]`))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := securityScanResponse(&model.CatalogMetricsArtifact{
				MetricsType: string(models.MetricsTypeSecurityScanReports),
				CustomProperties: map[string]model.MetadataValue{
					"metrics": {MetadataStructValue: &model.MetadataStructValue{StructValue: tc.encoded}},
				},
			})
			require.Error(t, err)
		})
	}
}
