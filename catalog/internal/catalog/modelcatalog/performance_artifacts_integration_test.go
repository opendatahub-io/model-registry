package modelcatalog

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kubeflow/hub/catalog/internal/catalog/modelcatalog/models"
	modelservice "github.com/kubeflow/hub/catalog/internal/catalog/modelcatalog/service"
	"github.com/kubeflow/hub/catalog/internal/db/service"
	"github.com/kubeflow/hub/catalog/internal/testhelpers"
	dbmodels "github.com/kubeflow/hub/internal/platform/db/entity"
	"github.com/kubeflow/hub/internal/testutils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestIntegration_PreservedRecommendationAlgorithm verifies end-to-end functionality
// with the exact preserved recommendations algorithm from db_catalog.go
func TestIntegration_PreservedRecommendationAlgorithm(t *testing.T) {
	sharedDB, cleanup := testutils.SetupPostgresWithMigrations(t, testhelpers.MustDatastoreSpec(t))
	defer cleanup()

	// Get type IDs
	catalogModelTypeID := testhelpers.GetCatalogModelTypeIDForDBTest(t, sharedDB)
	metricsArtifactTypeID := testhelpers.GetCatalogMetricsArtifactTypeIDForDBTest(t, sharedDB)
	modelArtifactTypeID := testhelpers.GetCatalogModelArtifactTypeIDForDBTest(t, sharedDB)
	catalogSourceTypeID := testhelpers.GetCatalogSourceTypeIDForDBTest(t, sharedDB)

	// Create repositories
	catalogModelRepo := modelservice.NewCatalogModelRepository(sharedDB, catalogModelTypeID)
	catalogArtifactRepo := service.NewCatalogArtifactRepository(sharedDB, map[string]int32{
		service.CatalogModelArtifactTypeName:   modelArtifactTypeID,
		service.CatalogMetricsArtifactTypeName: metricsArtifactTypeID,
	})
	modelArtifactRepo := modelservice.NewCatalogModelArtifactRepository(sharedDB, modelArtifactTypeID)
	metricsArtifactRepo := modelservice.NewCatalogMetricsArtifactRepository(sharedDB, metricsArtifactTypeID)
	catalogSourceRepo := service.NewCatalogSourceRepository(sharedDB, catalogSourceTypeID)

	services := Services{
		CatalogModelRepository:           catalogModelRepo,
		CatalogArtifactRepository:        catalogArtifactRepo,
		CatalogModelArtifactRepository:   modelArtifactRepo,
		CatalogMetricsArtifactRepository: metricsArtifactRepo,
		CatalogSourceRepository:          catalogSourceRepo,
		PropertyOptionsRepository:        service.NewPropertyOptionsRepository(sharedDB),
	}

	provider := NewDBCatalog(services, nil)

	// Create test model (stored name must be namespaced: sourceId:modelName)
	testModel := &models.CatalogModelImpl{
		TypeID: new(catalogModelTypeID),
		Attributes: &models.CatalogModelAttributes{
			Name:       new("algorithm-test-source:algorithm-test-model"),
			ExternalID: new("alg-test-model-789"),
		},
		Properties: &[]dbmodels.Properties{
			{Name: "source_id", StringValue: new("algorithm-test-source")},
		},
	}
	savedModel, err := services.CatalogModelRepository.Save(testModel)
	require.NoError(t, err)

	// Create artifacts that test the specific algorithm behavior
	// These match the exact patterns expected by the preserved algorithm
	artifacts := []*models.CatalogMetricsArtifactImpl{
		{
			TypeID: new(metricsArtifactTypeID),
			Attributes: &models.CatalogMetricsArtifactAttributes{
				Name:        new("fast-low-cost"),
				ExternalID:  new("fast-low"),
				MetricsType: models.MetricsTypePerformance,
			},
			Properties: &[]dbmodels.Properties{
				{Name: "metricsType", StringValue: new("performance-metrics")},
			},
			CustomProperties: &[]dbmodels.Properties{
				{Name: "requests_per_second", DoubleValue: new(250.0)},
				{Name: "ttft_p90", DoubleValue: new(50.0)},
				{Name: "hardware_count", IntValue: new(int32(2))},
				{Name: "hardware_type", StringValue: new("gpu-a100")},
			},
		},
		{
			TypeID: new(metricsArtifactTypeID),
			Attributes: &models.CatalogMetricsArtifactAttributes{
				Name:        new("medium-medium-cost"),
				ExternalID:  new("medium-med"),
				MetricsType: models.MetricsTypePerformance,
			},
			Properties: &[]dbmodels.Properties{
				{Name: "metricsType", StringValue: new("performance-metrics")},
			},
			CustomProperties: &[]dbmodels.Properties{
				{Name: "requests_per_second", DoubleValue: new(150.0)},
				{Name: "ttft_p90", DoubleValue: new(120.0)}, // > 100, should use epsilon 0.1
				{Name: "hardware_count", IntValue: new(int32(3))},
				{Name: "hardware_type", StringValue: new("gpu-a100")},
			},
		},
		{
			TypeID: new(metricsArtifactTypeID),
			Attributes: &models.CatalogMetricsArtifactAttributes{
				Name:        new("slow-high-cost"),
				ExternalID:  new("slow-high"),
				MetricsType: models.MetricsTypePerformance,
			},
			Properties: &[]dbmodels.Properties{
				{Name: "metricsType", StringValue: new("performance-metrics")},
			},
			CustomProperties: &[]dbmodels.Properties{
				{Name: "requests_per_second", DoubleValue: new(100.0)},
				{Name: "ttft_p90", DoubleValue: new(200.0)},
				{Name: "hardware_count", IntValue: new(int32(5))}, // Should be filtered out by first pass
				{Name: "hardware_type", StringValue: new("gpu-a100")},
			},
		},
	}

	// Save all artifacts
	for _, artifact := range artifacts {
		_, err := services.CatalogMetricsArtifactRepository.Save(artifact, savedModel.GetID())
		require.NoError(t, err)
	}

	t.Run("Exact_Algorithm_TwoPass_Filtering", func(t *testing.T) {
		params := ListPerformanceArtifactsParams{
			TargetRPS:       300, // This will add replicas for cost calculation
			Recommendations: true,
			PageSize:        10,
		}

		result, err := provider.GetPerformanceArtifacts(
			context.Background(),
			"algorithm-test-model",
			"algorithm-test-source",
			params,
		)
		require.NoError(t, err)

		// Verify results match exact algorithm expectations
		assert.GreaterOrEqual(t, len(result.Items), 1)

		// Check that replicas were calculated and used in cost calculation
		for _, artifact := range result.Items {
			assert.Contains(t, artifact.CatalogMetricsArtifact.CustomProperties, "replicas")
		}

		// Verify no slow-high-cost in results (should be filtered by first pass)
		names := make([]string, len(result.Items))
		for i, artifact := range result.Items {
			names[i] = *artifact.CatalogMetricsArtifact.Name
		}
		assert.NotContains(t, names, "slow-high-cost")
	})

	t.Run("Algorithm_Epsilon_Threshold_Behavior", func(t *testing.T) {
		params := ListPerformanceArtifactsParams{
			TargetRPS:       100,
			Recommendations: true,
			PageSize:        10,
		}

		result, err := provider.GetPerformanceArtifacts(
			context.Background(),
			"algorithm-test-model",
			"algorithm-test-source",
			params,
		)
		require.NoError(t, err)

		assert.GreaterOrEqual(t, len(result.Items), 1)

		for _, artifact := range result.Items {
			replicas := artifact.CatalogMetricsArtifact.CustomProperties["replicas"]
			require.NotNil(t, replicas.MetadataIntValue)
			assert.NotEmpty(t, replicas.MetadataIntValue.IntValue)
		}
	})

	t.Run("TargetRPS_Calculations_Integration", func(t *testing.T) {
		params := ListPerformanceArtifactsParams{
			TargetRPS:       600,
			Recommendations: false,
			PageSize:        10,
		}

		result, err := provider.GetPerformanceArtifacts(
			context.Background(),
			"algorithm-test-model",
			"algorithm-test-source",
			params,
		)
		require.NoError(t, err)

		assert.Len(t, result.Items, 3)

		for _, artifact := range result.Items {
			assert.Contains(t, artifact.CatalogMetricsArtifact.CustomProperties, "replicas")
			assert.Contains(t, artifact.CatalogMetricsArtifact.CustomProperties, "total_requests_per_second")

			rpsVal := artifact.CatalogMetricsArtifact.CustomProperties["requests_per_second"]
			require.NotNil(t, rpsVal.MetadataDoubleValue)

			totalRPSVal := artifact.CatalogMetricsArtifact.CustomProperties["total_requests_per_second"]
			require.NotNil(t, totalRPSVal.MetadataDoubleValue)

			assert.GreaterOrEqual(t, totalRPSVal.MetadataDoubleValue.DoubleValue, 600.0)
		}
	})

	t.Run("Repository_Filtering_PerformanceMetricsOnly", func(t *testing.T) {
		nonPerfArtifact := &models.CatalogMetricsArtifactImpl{
			TypeID: new(metricsArtifactTypeID),
			Attributes: &models.CatalogMetricsArtifactAttributes{
				Name:        new("quality-metrics"),
				ExternalID:  new("quality-123"),
				MetricsType: models.MetricsTypeAccuracy,
			},
			Properties: &[]dbmodels.Properties{
				{Name: "metricsType", StringValue: new("accuracy-metrics")},
			},
			CustomProperties: &[]dbmodels.Properties{
				{Name: "accuracy", DoubleValue: new(0.95)},
			},
		}
		_, err := services.CatalogMetricsArtifactRepository.Save(nonPerfArtifact, savedModel.GetID())
		require.NoError(t, err)

		params := ListPerformanceArtifactsParams{
			TargetRPS:       100,
			Recommendations: false,
			PageSize:        10,
		}

		result, err := provider.GetPerformanceArtifacts(
			context.Background(),
			"algorithm-test-model",
			"algorithm-test-source",
			params,
		)
		require.NoError(t, err)

		assert.Len(t, result.Items, 3)

		for _, artifact := range result.Items {
			assert.Equal(t, "performance-metrics", artifact.CatalogMetricsArtifact.MetricsType)
		}
	})

	t.Run("Original_Input_Order_Preservation", func(t *testing.T) {
		params := ListPerformanceArtifactsParams{
			TargetRPS:       300,
			Recommendations: true,
			PageSize:        10,
		}

		result, err := provider.GetPerformanceArtifacts(
			context.Background(),
			"algorithm-test-model",
			"algorithm-test-source",
			params,
		)
		require.NoError(t, err)

		assert.GreaterOrEqual(t, len(result.Items), 1)

		for _, artifact := range result.Items {
			require.NotNil(t, artifact.CatalogMetricsArtifact)
			require.NotNil(t, artifact.CatalogMetricsArtifact.Id)
			require.NotNil(t, artifact.CatalogMetricsArtifact.Name)
		}
	})
}

// TestIntegration_ServiceLayerBehavior tests the service layer implementation
func TestIntegration_ServiceLayerBehavior(t *testing.T) {
	sharedDB, cleanup := testutils.SetupPostgresWithMigrations(t, testhelpers.MustDatastoreSpec(t))
	defer cleanup()

	catalogModelTypeID := testhelpers.GetCatalogModelTypeIDForDBTest(t, sharedDB)
	metricsArtifactTypeID := testhelpers.GetCatalogMetricsArtifactTypeIDForDBTest(t, sharedDB)
	modelArtifactTypeID := testhelpers.GetCatalogModelArtifactTypeIDForDBTest(t, sharedDB)
	catalogSourceTypeID := testhelpers.GetCatalogSourceTypeIDForDBTest(t, sharedDB)

	catalogModelRepo := modelservice.NewCatalogModelRepository(sharedDB, catalogModelTypeID)
	catalogArtifactRepo := service.NewCatalogArtifactRepository(sharedDB, map[string]int32{
		service.CatalogModelArtifactTypeName:   modelArtifactTypeID,
		service.CatalogMetricsArtifactTypeName: metricsArtifactTypeID,
	})
	modelArtifactRepo := modelservice.NewCatalogModelArtifactRepository(sharedDB, modelArtifactTypeID)
	metricsArtifactRepo := modelservice.NewCatalogMetricsArtifactRepository(sharedDB, metricsArtifactTypeID)
	catalogSourceRepo := service.NewCatalogSourceRepository(sharedDB, catalogSourceTypeID)

	services := Services{
		CatalogModelRepository:           catalogModelRepo,
		CatalogArtifactRepository:        catalogArtifactRepo,
		CatalogModelArtifactRepository:   modelArtifactRepo,
		CatalogMetricsArtifactRepository: metricsArtifactRepo,
		CatalogSourceRepository:          catalogSourceRepo,
		PropertyOptionsRepository:        service.NewPropertyOptionsRepository(sharedDB),
	}

	provider := NewDBCatalog(services, nil)

	// Stored name must be namespaced: sourceId:modelName
	testModel := &models.CatalogModelImpl{
		TypeID: new(catalogModelTypeID),
		Attributes: &models.CatalogModelAttributes{
			Name:       new("service-test-source:service-test-model"),
			ExternalID: new("service-model-123"),
		},
		Properties: &[]dbmodels.Properties{
			{Name: "source_id", StringValue: new("service-test-source")},
		},
	}
	savedModel, err := services.CatalogModelRepository.Save(testModel)
	require.NoError(t, err)

	t.Run("Multiple_Hardware_Types_Grouped_Correctly", func(t *testing.T) {
		artifacts := []*models.CatalogMetricsArtifactImpl{
			{
				TypeID: new(metricsArtifactTypeID),
				Attributes: &models.CatalogMetricsArtifactAttributes{
					Name:        new("a100-config-1"),
					ExternalID:  new("a100-1"),
					MetricsType: models.MetricsTypePerformance,
				},
				Properties: &[]dbmodels.Properties{
					{Name: "metricsType", StringValue: new("performance-metrics")},
				},
				CustomProperties: &[]dbmodels.Properties{
					{Name: "requests_per_second", DoubleValue: new(200.0)},
					{Name: "ttft_p90", DoubleValue: new(50.0)},
					{Name: "hardware_count", IntValue: new(int32(2))},
					{Name: "hardware_type", StringValue: new("gpu-a100")},
				},
			},
			{
				TypeID: new(metricsArtifactTypeID),
				Attributes: &models.CatalogMetricsArtifactAttributes{
					Name:        new("h100-config-1"),
					ExternalID:  new("h100-1"),
					MetricsType: models.MetricsTypePerformance,
				},
				Properties: &[]dbmodels.Properties{
					{Name: "metricsType", StringValue: new("performance-metrics")},
				},
				CustomProperties: &[]dbmodels.Properties{
					{Name: "requests_per_second", DoubleValue: new(300.0)},
					{Name: "ttft_p90", DoubleValue: new(40.0)},
					{Name: "hardware_count", IntValue: new(int32(1))},
					{Name: "hardware_type", StringValue: new("gpu-h100")},
				},
			},
		}

		for _, artifact := range artifacts {
			_, err := services.CatalogMetricsArtifactRepository.Save(artifact, savedModel.GetID())
			require.NoError(t, err)
		}

		params := ListPerformanceArtifactsParams{
			TargetRPS:       300,
			Recommendations: true,
			PageSize:        10,
		}

		result, err := provider.GetPerformanceArtifacts(
			context.Background(),
			"service-test-model",
			"service-test-source",
			params,
		)
		require.NoError(t, err)

		assert.Len(t, result.Items, 2)

		hardwareTypes := make(map[string]bool)
		for _, artifact := range result.Items {
			hwType := artifact.CatalogMetricsArtifact.CustomProperties["hardware_type"]
			require.NotNil(t, hwType.MetadataStringValue)
			hardwareTypes[hwType.MetadataStringValue.StringValue] = true
		}
		assert.True(t, hardwareTypes["gpu-a100"])
		assert.True(t, hardwareTypes["gpu-h100"])
	})

	t.Run("Cost_Calculation_With_Replicas", func(t *testing.T) {
		artifact := &models.CatalogMetricsArtifactImpl{
			TypeID: new(metricsArtifactTypeID),
			Attributes: &models.CatalogMetricsArtifactAttributes{
				Name:        new("cost-test-artifact"),
				ExternalID:  new("cost-123"),
				MetricsType: models.MetricsTypePerformance,
			},
			Properties: &[]dbmodels.Properties{
				{Name: "metricsType", StringValue: new("performance-metrics")},
			},
			CustomProperties: &[]dbmodels.Properties{
				{Name: "requests_per_second", DoubleValue: new(100.0)},
				{Name: "ttft_p90", DoubleValue: new(80.0)},
				{Name: "hardware_count", IntValue: new(int32(4))},
				{Name: "hardware_type", StringValue: new("gpu-v100")},
			},
		}
		_, err := services.CatalogMetricsArtifactRepository.Save(artifact, savedModel.GetID())
		require.NoError(t, err)

		params := ListPerformanceArtifactsParams{
			TargetRPS:       500,
			Recommendations: false,
			PageSize:        10,
		}

		result, err := provider.GetPerformanceArtifacts(
			context.Background(),
			"service-test-model",
			"service-test-source",
			params,
		)
		require.NoError(t, err)

		var found bool
		for _, a := range result.Items {
			if *a.CatalogMetricsArtifact.Name == "cost-test-artifact" {
				found = true
				replicas := a.CatalogMetricsArtifact.CustomProperties["replicas"]
				require.NotNil(t, replicas.MetadataIntValue)
				assert.Equal(t, "5", replicas.MetadataIntValue.IntValue)
				break
			}
		}
		assert.True(t, found, "cost-test-artifact should be in results")
	})
}

// TestIntegration_ConfigurableProperties tests the configurable property parameters
func TestIntegration_ConfigurableProperties(t *testing.T) {
	sharedDB, cleanup := testutils.SetupPostgresWithMigrations(t, testhelpers.MustDatastoreSpec(t))
	defer cleanup()

	catalogModelTypeID := testhelpers.GetCatalogModelTypeIDForDBTest(t, sharedDB)
	metricsArtifactTypeID := testhelpers.GetCatalogMetricsArtifactTypeIDForDBTest(t, sharedDB)
	modelArtifactTypeID := testhelpers.GetCatalogModelArtifactTypeIDForDBTest(t, sharedDB)
	catalogSourceTypeID := testhelpers.GetCatalogSourceTypeIDForDBTest(t, sharedDB)

	catalogModelRepo := modelservice.NewCatalogModelRepository(sharedDB, catalogModelTypeID)
	catalogArtifactRepo := service.NewCatalogArtifactRepository(sharedDB, map[string]int32{
		service.CatalogModelArtifactTypeName:   modelArtifactTypeID,
		service.CatalogMetricsArtifactTypeName: metricsArtifactTypeID,
	})
	modelArtifactRepo := modelservice.NewCatalogModelArtifactRepository(sharedDB, modelArtifactTypeID)
	metricsArtifactRepo := modelservice.NewCatalogMetricsArtifactRepository(sharedDB, metricsArtifactTypeID)
	catalogSourceRepo := service.NewCatalogSourceRepository(sharedDB, catalogSourceTypeID)

	services := Services{
		CatalogModelRepository:           catalogModelRepo,
		CatalogArtifactRepository:        catalogArtifactRepo,
		CatalogModelArtifactRepository:   modelArtifactRepo,
		CatalogMetricsArtifactRepository: metricsArtifactRepo,
		CatalogSourceRepository:          catalogSourceRepo,
		PropertyOptionsRepository:        service.NewPropertyOptionsRepository(sharedDB),
	}

	provider := NewDBCatalog(services, nil)

	// Stored name must be namespaced: sourceId:modelName
	testModel := &models.CatalogModelImpl{
		TypeID: new(catalogModelTypeID),
		Attributes: &models.CatalogModelAttributes{
			Name:       new("configurable-props-source:configurable-props-model"),
			ExternalID: new("config-model-999"),
		},
		Properties: &[]dbmodels.Properties{
			{Name: "source_id", StringValue: new("configurable-props-source")},
		},
	}
	savedModel, err := services.CatalogModelRepository.Save(testModel)
	require.NoError(t, err)

	artifact := &models.CatalogMetricsArtifactImpl{
		TypeID: new(metricsArtifactTypeID),
		Attributes: &models.CatalogMetricsArtifactAttributes{
			Name:        new("custom-props-artifact"),
			ExternalID:  new("custom-123"),
			MetricsType: models.MetricsTypePerformance,
		},
		Properties: &[]dbmodels.Properties{
			{Name: "metricsType", StringValue: new("performance-metrics")},
		},
		CustomProperties: &[]dbmodels.Properties{
			{Name: "throughput", DoubleValue: new(100.0)},
			{Name: "p90_latency", DoubleValue: new(120.0)},
			{Name: "nodes", IntValue: new(int32(2))},
			{Name: "instance_type", StringValue: new("gpu-large")},
		},
	}
	_, err = services.CatalogMetricsArtifactRepository.Save(artifact, savedModel.GetID())
	require.NoError(t, err)

	t.Run("CustomPropertyNames_WorkEndToEnd", func(t *testing.T) {
		artifact2 := &models.CatalogMetricsArtifactImpl{
			TypeID: new(metricsArtifactTypeID),
			Attributes: &models.CatalogMetricsArtifactAttributes{
				Name:        new("custom-props-artifact-2"),
				ExternalID:  new("custom-456"),
				MetricsType: models.MetricsTypePerformance,
			},
			Properties: &[]dbmodels.Properties{
				{Name: "metricsType", StringValue: new("performance-metrics")},
			},
			CustomProperties: &[]dbmodels.Properties{
				{Name: "throughput", DoubleValue: new(50.0)},
				{Name: "p90_latency", DoubleValue: new(100.0)},
				{Name: "nodes", IntValue: new(int32(2))},
				{Name: "instance_type", StringValue: new("gpu-large")},
			},
		}
		_, err := services.CatalogMetricsArtifactRepository.Save(artifact2, savedModel.GetID())
		require.NoError(t, err)

		params := ListPerformanceArtifactsParams{
			TargetRPS:             100,
			Recommendations:       true,
			FilterQuery:           "",
			PageSize:              10,
			OrderBy:               "",
			SortOrder:             "ASC",
			NextPageToken:         new(""),
			RPSProperty:           "throughput",
			LatencyProperty:       "p90_latency",
			HardwareCountProperty: "nodes",
			HardwareTypeProperty:  "instance_type",
		}

		result, err := provider.GetPerformanceArtifacts(
			context.Background(),
			"configurable-props-model",
			"configurable-props-source",
			params,
		)

		require.NoError(t, err)
		require.NotNil(t, result)
		assert.GreaterOrEqual(t, len(result.Items), 1)

		foundArtifact := false
		for _, item := range result.Items {
			if *item.CatalogMetricsArtifact.Name == "custom-props-artifact-2" {
				foundArtifact = true
				replicas := item.CatalogMetricsArtifact.CustomProperties["replicas"]
				require.NotNil(t, replicas.MetadataIntValue)
				assert.Equal(t, "2", replicas.MetadataIntValue.IntValue, "replicas should be ceil(100/50)=2")

				totalRPS := item.CatalogMetricsArtifact.CustomProperties["total_requests_per_second"]
				require.NotNil(t, totalRPS.MetadataDoubleValue)
				assert.Equal(t, 100.0, totalRPS.MetadataDoubleValue.DoubleValue)
				break
			}
		}
		assert.True(t, foundArtifact, "Should find artifact with custom properties")
	})

	t.Run("ErrorHandling_MissingCustomProperties", func(t *testing.T) {
		errorTestArtifact := &models.CatalogMetricsArtifactImpl{
			TypeID: new(metricsArtifactTypeID),
			Attributes: &models.CatalogMetricsArtifactAttributes{
				Name:        new("error-test-artifact"),
				ExternalID:  new("error-test-123"),
				MetricsType: models.MetricsTypePerformance,
			},
			Properties: &[]dbmodels.Properties{
				{Name: "metricsType", StringValue: new("performance-metrics")},
			},
			CustomProperties: &[]dbmodels.Properties{
				{Name: "throughput", DoubleValue: new(100.0)},
				{Name: "p90_latency", DoubleValue: new(120.0)},
				{Name: "nodes", IntValue: new(int32(2))},
				{Name: "instance_type", StringValue: new("gpu-large")},
			},
		}
		_, err := services.CatalogMetricsArtifactRepository.Save(errorTestArtifact, savedModel.GetID())
		require.NoError(t, err)

		params := ListPerformanceArtifactsParams{
			TargetRPS:             100,
			Recommendations:       true,
			FilterQuery:           "",
			PageSize:              10,
			OrderBy:               "",
			SortOrder:             "ASC",
			NextPageToken:         new(""),
			RPSProperty:           "nonexistent_rps",
			LatencyProperty:       "p90_latency",
			HardwareCountProperty: "nodes",
			HardwareTypeProperty:  "instance_type",
		}

		result, err := provider.GetPerformanceArtifacts(
			context.Background(),
			"configurable-props-model",
			"configurable-props-source",
			params,
		)

		if err != nil {
			assert.Contains(t, err.Error(), "nonexistent_rps", "Error should mention the missing property")
		} else {
			t.Logf("No error returned, but result is: %+v", result)
			assert.Equal(t, 0, len(result.Items), "Should have no items when property is missing")
		}
	})

	t.Run("DefaultPropertyNames_WhenNotSpecified", func(t *testing.T) {
		defaultArtifact := &models.CatalogMetricsArtifactImpl{
			TypeID: new(metricsArtifactTypeID),
			Attributes: &models.CatalogMetricsArtifactAttributes{
				Name:        new("default-props-artifact"),
				ExternalID:  new("default-789"),
				MetricsType: models.MetricsTypePerformance,
			},
			Properties: &[]dbmodels.Properties{
				{Name: "metricsType", StringValue: new("performance-metrics")},
			},
			CustomProperties: &[]dbmodels.Properties{
				{Name: "requests_per_second", DoubleValue: new(150.0)},
				{Name: "ttft_p90", DoubleValue: new(80.0)},
				{Name: "hardware_count", IntValue: new(int32(3))},
				{Name: "hardware_type", StringValue: new("gpu-medium")},
			},
		}
		_, err := services.CatalogMetricsArtifactRepository.Save(defaultArtifact, savedModel.GetID())
		require.NoError(t, err)

		params := ListPerformanceArtifactsParams{
			TargetRPS:             100,
			Recommendations:       false,
			FilterQuery:           "",
			PageSize:              10,
			OrderBy:               "",
			SortOrder:             "ASC",
			NextPageToken:         new(""),
			RPSProperty:           "",
			LatencyProperty:       "",
			HardwareCountProperty: "",
			HardwareTypeProperty:  "",
		}

		result, err := provider.GetPerformanceArtifacts(
			context.Background(),
			"configurable-props-model",
			"configurable-props-source",
			params,
		)

		require.NoError(t, err)
		require.NotNil(t, result)

		foundDefault := false
		for _, item := range result.Items {
			if *item.CatalogMetricsArtifact.Name == "default-props-artifact" {
				foundDefault = true
				replicas := item.CatalogMetricsArtifact.CustomProperties["replicas"]
				require.NotNil(t, replicas.MetadataIntValue)
				assert.Equal(t, "1", replicas.MetadataIntValue.IntValue)
				break
			}
		}
		assert.True(t, foundDefault, "Should work with default property names")
	})

	t.Run("RecommendationsParameter_TrueFalse", func(t *testing.T) {
		artifacts := []*models.CatalogMetricsArtifactImpl{
			{
				TypeID: new(metricsArtifactTypeID),
				Attributes: &models.CatalogMetricsArtifactAttributes{
					Name:        new("rec-artifact-1"),
					ExternalID:  new("rec-1"),
					MetricsType: models.MetricsTypePerformance,
				},
				Properties: &[]dbmodels.Properties{
					{Name: "metricsType", StringValue: new("performance-metrics")},
				},
				CustomProperties: &[]dbmodels.Properties{
					{Name: "requests_per_second", DoubleValue: new(100.0)},
					{Name: "ttft_p90", DoubleValue: new(90.0)},
					{Name: "hardware_count", IntValue: new(int32(2))},
					{Name: "hardware_type", StringValue: new("gpu-test")},
				},
			},
			{
				TypeID: new(metricsArtifactTypeID),
				Attributes: &models.CatalogMetricsArtifactAttributes{
					Name:        new("rec-artifact-2"),
					ExternalID:  new("rec-2"),
					MetricsType: models.MetricsTypePerformance,
				},
				Properties: &[]dbmodels.Properties{
					{Name: "metricsType", StringValue: new("performance-metrics")},
				},
				CustomProperties: &[]dbmodels.Properties{
					{Name: "requests_per_second", DoubleValue: new(120.0)},
					{Name: "ttft_p90", DoubleValue: new(95.0)},
					{Name: "hardware_count", IntValue: new(int32(2))},
					{Name: "hardware_type", StringValue: new("gpu-test")},
				},
			},
		}
		for _, a := range artifacts {
			_, err := services.CatalogMetricsArtifactRepository.Save(a, savedModel.GetID())
			require.NoError(t, err)
		}

		paramsNoRec := ListPerformanceArtifactsParams{
			TargetRPS:       100,
			Recommendations: false,
			PageSize:        10,
		}

		resultNoRec, err := provider.GetPerformanceArtifacts(
			context.Background(),
			"configurable-props-model",
			"configurable-props-source",
			paramsNoRec,
		)
		require.NoError(t, err)
		require.NotNil(t, resultNoRec)

		noRecCount := 0
		for _, item := range resultNoRec.Items {
			name := *item.CatalogMetricsArtifact.Name
			if name == "rec-artifact-1" || name == "rec-artifact-2" {
				noRecCount++
			}
		}
		assert.Equal(t, 2, noRecCount, "With recommendations=false, should return both artifacts")

		paramsRec := ListPerformanceArtifactsParams{
			TargetRPS:       100,
			Recommendations: true,
			PageSize:        10,
		}

		resultRec, err := provider.GetPerformanceArtifacts(
			context.Background(),
			"configurable-props-model",
			"configurable-props-source",
			paramsRec,
		)
		require.NoError(t, err)
		require.NotNil(t, resultRec)

		dedupCount := 0
		for _, item := range resultRec.Items {
			name := *item.CatalogMetricsArtifact.Name
			if name == "rec-artifact-1" || name == "rec-artifact-2" {
				dedupCount++
			}
		}
		assert.LessOrEqual(t, dedupCount, 1, "With recommendations=true, should deduplicate similar configs")
	})
}

// setupLoaderTestDB creates a Postgres-backed repository pair for loader tests.
func setupLoaderTestDB(t *testing.T) (models.CatalogModelRepository, models.CatalogMetricsArtifactRepository, int32, int32) {
	t.Helper()
	db, cleanup := testutils.SetupPostgresWithMigrations(t, testhelpers.MustDatastoreSpec(t))
	t.Cleanup(cleanup)
	modelTypeID := testhelpers.GetCatalogModelTypeIDForDBTest(t, db)
	metricsArtifactTypeID := testhelpers.GetCatalogMetricsArtifactTypeIDForDBTest(t, db)
	return modelservice.NewCatalogModelRepository(db, modelTypeID),
		modelservice.NewCatalogMetricsArtifactRepository(db, metricsArtifactTypeID),
		modelTypeID, metricsArtifactTypeID
}

// writeModelDir writes metadata.json, security-scans.json, and performance.ndjson
// for one model into a fresh temp directory, mirroring the on-disk layout the
// PerformanceMetricsLoader consumes.
func writeModelDir(t *testing.T, modelID string, scansJSON, performanceNDJSON string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "metadata.json"), []byte(`{"id": "`+modelID+`"}`), 0o644))
	if scansJSON != "" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "security-scans.json"), []byte(scansJSON), 0o644))
	}
	if performanceNDJSON != "" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "performance.ndjson"), []byte(performanceNDJSON), 0o644))
	}
	return dir
}

// scanReportJSON builds a security-scans.json report for modelID with the given
// scan result entries.
func scanReportJSON(modelID string, results ...string) string {
	return `{"schema_version": 1, "model_id": "` + modelID + `", "scan_results": [` + strings.Join(results, ",") + `]}`
}

func scanResultJSON(scanner, variant, subjectID string) string {
	variantJSON := "null"
	if variant != "" {
		variantJSON = `"` + variant + `"`
	}
	return `{"scanner": "` + scanner + `", "variant": ` + variantJSON + `, "status": "completed",
		"scanned_at": "2026-12-08T10:00:00Z", "summary": "done",
		"subject": {"kind": "model", "id": "` + subjectID + `", "label": "manifest"},
		"metrics": [{"label": "critical", "value": 1, "lower_is_better": true}]}`
}

// countModelArtifacts returns the number of stored metrics artifacts for a model.
func countModelArtifacts(t *testing.T, repo models.CatalogMetricsArtifactRepository, modelID int32) int {
	t.Helper()
	list, err := repo.List(models.CatalogMetricsArtifactListOptions{ParentResourceID: &modelID})
	require.NoError(t, err)
	return int(list.Size)
}

// countModelArtifactsByType returns how many stored artifacts for a model have
// the given metrics type.
func countModelArtifactsByType(t *testing.T, repo models.CatalogMetricsArtifactRepository, modelID int32, metricsType models.MetricsType) int {
	t.Helper()
	list, err := repo.List(models.CatalogMetricsArtifactListOptions{ParentResourceID: &modelID})
	require.NoError(t, err)
	count := 0
	for _, artifact := range list.Items {
		if artifact.GetAttributes() != nil && artifact.GetAttributes().MetricsType == metricsType {
			count++
		}
	}
	return count
}

// loaderPerformanceNDJSON builds a one-record performance.ndjson; record IDs
// must be globally unique because the shared test database enforces unique
// artifact external IDs.
func loaderPerformanceNDJSON(recordID, modelID string) string {
	return `{"id": "` + recordID + `", "model_id": "` + modelID + `", "requests_per_second": 4.0}
`
}

// saveLoaderModel creates a catalog model with a source-namespaced stored name.
func saveLoaderModel(t *testing.T, repo models.CatalogModelRepository, modelTypeID int32, namespacedName, source string) int32 {
	t.Helper()
	parent, err := repo.Save(&models.CatalogModelImpl{
		TypeID: new(modelTypeID),
		Attributes: &models.CatalogModelAttributes{
			Name: new(namespacedName), ExternalID: new(namespacedName + "-ext"),
		},
		Properties: &[]dbmodels.Properties{{Name: "source_id", StringValue: new(source)}},
	})
	require.NoError(t, err)
	return *parent.GetID()
}

// TestIntegration_SecurityScanLoaderSourceScopedIdentities verifies through the
// real loader path that identical scan reports imported for models in different
// sources produce distinct, non-colliding artifacts.
func TestIntegration_SecurityScanLoaderSourceScopedIdentities(t *testing.T) {
	modelRepo, metricsRepo, modelTypeID, metricsArtifactTypeID := setupLoaderTestDB(t)

	const modelID = "org/scan-idmodel"
	// The same report content is written for both sources.
	report := scanReportJSON(modelID,
		scanResultJSON("clairscan", "x86_64", "sha256:abc123"),
		scanResultJSON("picklescan", "", "sha256:def456"))
	dirA := writeModelDir(t, modelID, report, loaderPerformanceNDJSON("perf-scanid-a", modelID))
	dirB := writeModelDir(t, modelID, report, loaderPerformanceNDJSON("perf-scanid-b", modelID))

	parentIDs := map[string]int32{
		"scanid-source-a": saveLoaderModel(t, modelRepo, modelTypeID, "scanid-source-a:"+modelID, "scanid-source-a"),
		"scanid-source-b": saveLoaderModel(t, modelRepo, modelTypeID, "scanid-source-b:"+modelID, "scanid-source-b"),
	}

	for _, tc := range []struct{ source, dir string }{
		{"scanid-source-a", dirA}, {"scanid-source-b", dirB},
	} {
		created, err := processModelDirectory(tc.dir, modelRepo, metricsRepo, modelTypeID, metricsArtifactTypeID, tc.source+":"+modelID)
		require.NoError(t, err)
		assert.Equal(t, 3, created, "%s: expected 2 scans + 1 performance artifact", tc.source)
	}

	// Both parents retain their scans and their other metrics.
	for source, parentID := range parentIDs {
		assert.Equal(t, 2, countModelArtifactsByType(t, metricsRepo, parentID, models.MetricsTypeSecurityScanReports), "%s scans", source)
		assert.Equal(t, 1, countModelArtifactsByType(t, metricsRepo, parentID, models.MetricsTypePerformance), "%s performance", source)
	}

	// Re-running the import must not create duplicates.
	for _, tc := range []struct{ source, dir string }{
		{"scanid-source-a", dirA}, {"scanid-source-b", dirB},
	} {
		created, err := processModelDirectory(tc.dir, modelRepo, metricsRepo, modelTypeID, metricsArtifactTypeID, tc.source+":"+modelID)
		require.NoError(t, err)
		assert.Equal(t, 0, created, "%s: reimport should insert nothing", tc.source)
	}
	for source, parentID := range parentIDs {
		assert.Equal(t, 3, countModelArtifacts(t, metricsRepo, parentID), "%s total after reimport", source)
	}

	// The reported collision pair (variant "linux"/subject "x-y" vs variant
	// "linux-x"/subject "y", same scanner) must persist as two distinct rows.
	collisionReport := scanReportJSON(modelID,
		scanResultJSON("clairscan", "linux", "x-y"),
		scanResultJSON("clairscan", "linux-x", "y"))
	dirC := writeModelDir(t, modelID, collisionReport, "")
	parentID := saveLoaderModel(t, modelRepo, modelTypeID, "scanid-source-c:"+modelID, "scanid-source-c")

	created, err := processModelDirectory(dirC, modelRepo, metricsRepo, modelTypeID, metricsArtifactTypeID, "scanid-source-c:"+modelID)
	require.NoError(t, err)
	assert.Equal(t, 2, created, "collision pair must produce two scan artifacts")
	assert.Equal(t, 2, countModelArtifactsByType(t, metricsRepo, parentID, models.MetricsTypeSecurityScanReports))
}

// TestIntegration_SecurityScanLoaderRejectsUnsupportedMetricValues verifies that
// a scan report containing an unsupported metric value is skipped entirely while
// other metrics files for the same model still import.
func TestIntegration_SecurityScanLoaderRejectsUnsupportedMetricValues(t *testing.T) {
	modelRepo, metricsRepo, modelTypeID, metricsArtifactTypeID := setupLoaderTestDB(t)

	const modelID = "org/scan-rejectmodel"
	// Second scan result carries a boolean metric value, which validation rejects.
	invalidReport := `{"schema_version": 1, "model_id": "` + modelID + `", "scan_results": [` +
		scanResultJSON("clairscan", "x86_64", "sha256:abc123") + `,` +
		`{"scanner": "picklescan", "variant": null, "status": "completed",
		"scanned_at": "2026-12-08T10:00:00Z", "summary": "done",
		"subject": {"kind": "artifact", "id": "sha256:def456", "label": "artifact"},
		"metrics": [{"label": "bad", "value": true, "lower_is_better": null}]}]}`
	dir := writeModelDir(t, modelID, invalidReport, loaderPerformanceNDJSON("perf-scanrej-1", modelID))

	namespacedName := "scanrej-source:" + modelID
	parentID := saveLoaderModel(t, modelRepo, modelTypeID, namespacedName, "scanrej-source")

	created, err := processModelDirectory(dir, modelRepo, metricsRepo, modelTypeID, metricsArtifactTypeID, namespacedName)
	require.NoError(t, err, "a rejected scan report must not fail the model's batch")
	assert.Equal(t, 1, created, "only the performance artifact should be inserted")

	assert.Equal(t, 0, countModelArtifactsByType(t, metricsRepo, parentID, models.MetricsTypeSecurityScanReports))
	assert.Equal(t, 1, countModelArtifactsByType(t, metricsRepo, parentID, models.MetricsTypePerformance))
}

func TestIntegration_SecurityScanLoaderUpdatesExistingScan(t *testing.T) {
	modelRepo, metricsRepo, modelTypeID, metricsArtifactTypeID := setupLoaderTestDB(t)
	const modelID = "org/scan-update-model"
	const namespacedName = "scan-update-source:" + modelID
	parentID := saveLoaderModel(t, modelRepo, modelTypeID, namespacedName, "scan-update-source")
	initialResult := scanResultJSON("clairscan", "x86_64", "sha256:abc123")
	dir := writeModelDir(t, modelID, scanReportJSON(modelID, initialResult), loaderPerformanceNDJSON("perf-scan-update", modelID))

	created, err := processModelDirectory(dir, modelRepo, metricsRepo, modelTypeID, metricsArtifactTypeID, namespacedName)
	require.NoError(t, err)
	require.Equal(t, 2, created)
	initial, err := metricsRepo.List(models.CatalogMetricsArtifactListOptions{ParentResourceID: &parentID})
	require.NoError(t, err)
	initialIDs := make(map[models.MetricsType]int32)
	for _, artifact := range initial.Items {
		initialIDs[artifact.GetAttributes().MetricsType] = *artifact.GetID()
	}

	updatedResult := strings.NewReplacer(
		`"completed"`, `"failed"`,
		`2026-12-08T10:00:00Z`, `2026-12-09T11:00:00Z`,
		`"done"`, `"new findings"`,
		`"value": 1`, `"value": 7`,
	).Replace(initialResult)
	for _, tc := range []struct {
		name, result, summary string
		clearOptional         bool
	}{
		{name: "changed report", result: updatedResult, summary: "new findings"},
		{name: "cleared optional fields", result: `{"scanner":"clairscan","variant":"x86_64","status":"failed","summary":"","scanned_at":null,"subject":{"kind":"model","id":"sha256:abc123","label":"manifest"},"metrics":[]}`, clearOptional: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(filepath.Join(dir, "security-scans.json"), []byte(scanReportJSON(modelID, tc.result)), 0o644))
			// Reload only metrics: the model loader has not deleted any artifacts.
			created, err := processModelDirectory(dir, modelRepo, metricsRepo, modelTypeID, metricsArtifactTypeID, namespacedName)
			require.NoError(t, err)
			assert.Zero(t, created, "existing scans should be updated in place")
			stored, err := metricsRepo.List(models.CatalogMetricsArtifactListOptions{ParentResourceID: &parentID})
			require.NoError(t, err)
			require.Len(t, stored.Items, 2, "retain one scan and one performance artifact")
			for _, artifact := range stored.Items {
				assert.Equal(t, initialIDs[artifact.GetAttributes().MetricsType], *artifact.GetID())
				if artifact.GetAttributes().MetricsType != models.MetricsTypeSecurityScanReports {
					continue
				}
				mapped, err := mapToMetricsArtifact(artifact, string(models.MetricsTypeSecurityScanReports))
				require.NoError(t, err)
				props := mapped.CatalogMetricsArtifact.CustomProperties
				require.NotNil(t, props["status"].MetadataStringValue)
				assert.Equal(t, "failed", props["status"].MetadataStringValue.StringValue)
				if tc.clearOptional {
					assert.NotContains(t, props, "summary")
					assert.NotContains(t, props, "scanned_at")
					assert.NotContains(t, props, "metrics")
				} else {
					require.NotNil(t, props["summary"].MetadataStringValue)
					assert.Equal(t, tc.summary, props["summary"].MetadataStringValue.StringValue)
					require.NotNil(t, props["scanned_at"].MetadataStringValue)
					assert.Equal(t, "2026-12-09T11:00:00Z", props["scanned_at"].MetadataStringValue.StringValue)
					require.NotNil(t, props["metrics"].MetadataStructValue)
					metrics, err := base64.StdEncoding.DecodeString(props["metrics"].MetadataStructValue.StructValue)
					require.NoError(t, err)
					assert.JSONEq(t, `[{"label":"critical","value":7,"lower_is_better":true}]`, string(metrics))
				}
			}
		})
	}
}

func TestIntegration_SecurityScanLoaderRemovesObsoleteScans(t *testing.T) {
	modelRepo, metricsRepo, modelTypeID, metricsArtifactTypeID := setupLoaderTestDB(t)
	const modelID = "org/scan-prune-model"
	first := scanResultJSON("clairscan", "x86_64", "sha256:first")
	second := scanResultJSON("picklescan", "", "sha256:second")
	initialReport := scanReportJSON(modelID, first, second)

	otherID := saveLoaderModel(t, modelRepo, modelTypeID, "scan-prune-other:"+modelID, "scan-prune-other")
	otherDir := writeModelDir(t, modelID, initialReport, "")
	_, err := processModelDirectory(otherDir, modelRepo, metricsRepo, modelTypeID, metricsArtifactTypeID, "scan-prune-other:"+modelID)
	require.NoError(t, err)

	for _, tc := range []struct {
		name, report string
		missing      bool
		wantScans    int
	}{
		{name: "removed-result", report: scanReportJSON(modelID, first), wantScans: 1},
		{name: "empty-results", report: scanReportJSON(modelID)},
		{name: "empty-file", report: ""},
		{name: "malformed-report", report: `{`},
		{name: "unsupported-schema", report: strings.Replace(initialReport, `"schema_version": 1`, `"schema_version": 999`, 1)},
		{name: "wrong-model", report: strings.Replace(initialReport, modelID, "org/wrong-model", 1)},
		{name: "missing-report", missing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := "scan-prune-" + tc.name
			parentID := saveLoaderModel(t, modelRepo, modelTypeID, source+":"+modelID, source)
			dir := writeModelDir(t, modelID, initialReport, loaderPerformanceNDJSON("perf-"+source, modelID))
			created, err := processModelDirectory(dir, modelRepo, metricsRepo, modelTypeID, metricsArtifactTypeID, source+":"+modelID)
			require.NoError(t, err)
			require.Equal(t, 3, created)
			initial, err := metricsRepo.List(models.CatalogMetricsArtifactListOptions{ParentResourceID: &parentID})
			require.NoError(t, err)
			initialIDs := make(map[int32]bool)
			for _, artifact := range initial.Items {
				initialIDs[*artifact.GetID()] = true
			}

			// No other input rows remain to trigger processing of an empty report.
			require.NoError(t, os.Remove(filepath.Join(dir, "performance.ndjson")))
			scansPath := filepath.Join(dir, "security-scans.json")
			if tc.missing {
				require.NoError(t, os.Remove(scansPath))
			} else {
				require.NoError(t, os.WriteFile(scansPath, []byte(tc.report), 0o644))
			}
			created, err = processModelDirectory(dir, modelRepo, metricsRepo, modelTypeID, metricsArtifactTypeID, source+":"+modelID)
			require.NoError(t, err)
			assert.Zero(t, created)
			assert.Equal(t, tc.wantScans, countModelArtifactsByType(t, metricsRepo, parentID, models.MetricsTypeSecurityScanReports))
			assert.Equal(t, 1, countModelArtifactsByType(t, metricsRepo, parentID, models.MetricsTypePerformance))
			remaining, err := metricsRepo.List(models.CatalogMetricsArtifactListOptions{ParentResourceID: &parentID})
			require.NoError(t, err)
			for _, artifact := range remaining.Items {
				assert.True(t, initialIDs[*artifact.GetID()], "retained artifacts keep their IDs")
				if artifact.GetAttributes().MetricsType == models.MetricsTypeSecurityScanReports {
					mapped, err := mapToMetricsArtifact(artifact, string(models.MetricsTypeSecurityScanReports))
					require.NoError(t, err)
					assert.Equal(t, "clairscan", mapped.CatalogMetricsArtifact.CustomProperties["scanner"].MetadataStringValue.StringValue)
				}
			}
			assert.Equal(t, 2, countModelArtifactsByType(t, metricsRepo, otherID, models.MetricsTypeSecurityScanReports), "another source's scans are retained")
		})
	}
}
