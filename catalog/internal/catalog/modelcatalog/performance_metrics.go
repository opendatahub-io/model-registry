package modelcatalog

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/golang/glog"
	dbmodels "github.com/kubeflow/hub/catalog/internal/catalog/modelcatalog/models"
	"github.com/kubeflow/hub/catalog/internal/db/service"
	models "github.com/kubeflow/hub/internal/platform/db/entity"
)

// metadataJSON represents the minimal structure needed from metadata.json files
// Only the ID field is needed to look up existing models
type metadataJSON struct {
	ID                string   `json:"id"`                  // Maps to model name for lookup
	OverallAccuracy   *float64 `json:"overall_accuracy"`    // Overall accuracy score for the model
	Size              *string  `json:"size"`                // Model parameter count (e.g., "8B params")
	TensorType        *string  `json:"tensor_type"`         // Data precision (e.g., "FP16", "INT4")
	VariantGroupID    *string  `json:"variant_group_id"`    // UUID linking model variants together
	MinVRAMGB         *float64 `json:"min_vram_gb"`         // Minimum VRAM required in GB (e.g., 466.0)
	ModelcarImageSize *float64 `json:"modelcar_image_size"` // Modelcar image size in GB (e.g., 405.19)
}

// parseMetadataJSON parses JSON data into metadataJSON struct, extracting only the ID field
func parseMetadataJSON(data []byte) (metadataJSON, error) {
	var metadata metadataJSON
	if err := json.Unmarshal(data, &metadata); err != nil {
		return metadataJSON{}, fmt.Errorf("failed to unmarshal JSON: %v", err)
	}

	if metadata.ID == "" {
		return metadataJSON{}, fmt.Errorf("missing required 'id' field in metadata")
	}

	return metadata, nil
}

// evaluationRecord represents a single evaluation result from evaluations.ndjson.
// Records contribute to the aggregate accuracy-metrics artifact, and complete
// records are also retained as individual evaluation-metrics artifacts.
type evaluationRecord struct {
	// Core fields needed to associate evaluation with model
	ID           string   `json:"id"`
	ModelID      string   `json:"model_id"`
	RunID        string   `json:"run_id"`
	Evaluation   string   `json:"evaluation"`
	Category     string   `json:"category"`
	Benchmark    string   `json:"benchmark"`
	Description  string   `json:"description"`
	Result       *float64 `json:"result"`
	ResultMetric string   `json:"result_metric"`
	CreatedAt    *int64   `json:"created_at"`
	UpdatedAt    *int64   `json:"updated_at"`

	// CustomProperties captures all other fields dynamically
	CustomProperties map[string]any `json:"-"`
}

var evaluationCategoryPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// UnmarshalJSON implements custom JSON unmarshaling to capture all undefined fields as CustomProperties
func (er *evaluationRecord) UnmarshalJSON(data []byte) error {
	// First unmarshal into a generic map to get all fields
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	// Extract the core fields
	if id, ok := raw["id"].(string); ok {
		er.ID = id
	}
	if modelID, ok := raw["model_id"].(string); ok {
		er.ModelID = modelID
	}
	if runID, ok := raw["run_id"].(string); ok {
		er.RunID = runID
	}
	if evaluation, ok := raw["evaluation"].(string); ok {
		er.Evaluation = evaluation
	}
	if category, ok := raw["category"].(string); ok {
		er.Category = category
	}
	if benchmark, ok := raw["benchmark"].(string); ok {
		er.Benchmark = benchmark
	}
	if description, ok := raw["description"].(string); ok {
		er.Description = description
	}
	if result, ok := raw["result"].(float64); ok {
		er.Result = &result
	}
	if resultMetric, ok := raw["result_metric"].(string); ok {
		er.ResultMetric = resultMetric
	}
	if createdAt, ok := timestampFromJSONValue(raw["created_at"]); ok {
		er.CreatedAt = &createdAt
	}
	if updatedAt, ok := timestampFromJSONValue(raw["updated_at"]); ok {
		er.UpdatedAt = &updatedAt
	}

	// Initialize CustomProperties if nil
	if er.CustomProperties == nil {
		er.CustomProperties = make(map[string]any)
	}

	// Copy all fields to CustomProperties, including the core ones
	maps.Copy(er.CustomProperties, raw)

	return nil
}

// timestampFromJSONValue converts an integer-valued JSON number to an epoch
// timestamp without accepting fractional or negative values.
func timestampFromJSONValue(value any) (int64, bool) {
	number, ok := value.(float64)
	if !ok || number < 0 || number != float64(int64(number)) {
		return 0, false
	}
	return int64(number), true
}

// validateDetailedEvaluation ensures a record can safely be exposed as an
// evaluation-metrics artifact. Legacy evaluation rows may still contribute to
// the aggregate accuracy artifact, but are not exposed as incomplete details.
func (er evaluationRecord) validateDetailedEvaluation(expectedModelID string) error {
	requiredStrings := []struct {
		name  string
		value string
	}{
		{name: "id", value: er.ID},
		{name: "model_id", value: er.ModelID},
		{name: "run_id", value: er.RunID},
		{name: "evaluation", value: er.Evaluation},
		{name: "category", value: er.Category},
		{name: "benchmark", value: er.Benchmark},
		{name: "description", value: er.Description},
		{name: "result_metric", value: er.ResultMetric},
	}
	for _, field := range requiredStrings {
		if strings.TrimSpace(field.value) == "" {
			return fmt.Errorf("missing required %s", field.name)
		}
	}
	if er.ModelID != expectedModelID {
		return fmt.Errorf("model_id %q does not match metadata id %q", er.ModelID, expectedModelID)
	}
	if er.Result == nil {
		return fmt.Errorf("missing or non-numeric required result")
	}
	if !evaluationCategoryPattern.MatchString(er.Category) {
		return fmt.Errorf("category %q is not lowercase kebab-case", er.Category)
	}
	if er.CreatedAt == nil {
		return fmt.Errorf("missing or invalid required created_at")
	}
	if _, present := er.CustomProperties["updated_at"]; present && er.UpdatedAt == nil {
		return fmt.Errorf("invalid updated_at")
	}
	if er.UpdatedAt != nil && *er.UpdatedAt < *er.CreatedAt {
		return fmt.Errorf("updated_at precedes created_at")
	}
	return nil
}

func filterEvaluationRecordsForModel(records []evaluationRecord, expectedModelID string) []evaluationRecord {
	filtered := make([]evaluationRecord, 0, len(records))
	for _, record := range records {
		if record.ModelID != "" && record.ModelID != expectedModelID {
			glog.Warningf("Evaluation record %q has model_id %q, expected %q; skipping", record.ID, record.ModelID, expectedModelID)
			continue
		}
		filtered = append(filtered, record)
	}
	return filtered
}

// performanceRecord represents a single performance result from performance.ndjson
// Only minimal fields needed for association are explicitly defined
type performanceRecord struct {
	// Core fields needed to associate performance data with model
	ID      string `json:"id"`
	ModelID string `json:"model_id"`

	// CustomProperties captures remaining fields dynamically
	CustomProperties map[string]any `json:"-"`
}

// UnmarshalJSON implements custom JSON unmarshaling to capture all undefined fields as CustomProperties
func (pr *performanceRecord) UnmarshalJSON(data []byte) error {
	// First unmarshal into a generic map to get all fields
	var raw map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&raw); err != nil {
		return err
	}

	// Extract the core fields
	if id, ok := raw["id"].(string); ok {
		pr.ID = id
	}
	if pr.ID == "" {
		if configID, ok := raw["config_id"].(string); ok && configID != "" {
			pr.ID = configID
		}
	}
	if modelID, ok := raw["model_id"].(string); ok {
		pr.ModelID = modelID
	}

	// Initialize CustomProperties if nil
	if pr.CustomProperties == nil {
		pr.CustomProperties = make(map[string]any)
	}

	// Copy all fields to CustomProperties, including the core ones
	maps.Copy(pr.CustomProperties, raw)

	return nil
}

// securityEvaluationRecord represents a single security evaluation result from security-evaluations.ndjson
type securityEvaluationRecord struct {
	// Core fields needed to associate security data with model
	ID      string `json:"id"`
	ModelID string `json:"model_id"`

	// CustomProperties captures remaining fields dynamically
	CustomProperties map[string]any `json:"-"`
}

// UnmarshalJSON implements custom JSON unmarshaling to capture all undefined fields as CustomProperties
func (sr *securityEvaluationRecord) UnmarshalJSON(data []byte) error {
	var raw map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&raw); err != nil {
		return err
	}

	if id, ok := raw["id"].(string); ok {
		sr.ID = id
	}
	if modelID, ok := raw["model_id"].(string); ok {
		sr.ModelID = modelID
	}

	if sr.CustomProperties == nil {
		sr.CustomProperties = make(map[string]any)
	}

	maps.Copy(sr.CustomProperties, raw)

	return nil
}

// securityScanSubject identifies the entity a scan was run against: either a
// ModelCar image manifest digest or an OCI artifact digest, per subject.kind.
type securityScanSubject struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Label string `json:"label"`
}

// securityScanMetric is one metric row within a scan result. LowerIsBetter is
// a tri-state: nil means the direction is unspecified. Value is preserved as
// JSON because the producer exports strings as well as numeric values.
type securityScanMetric struct {
	Label         string          `json:"label"`
	Value         json.RawMessage `json:"value"`
	LowerIsBetter *bool           `json:"lower_is_better"`
	Key           *string         `json:"key,omitempty"`
	NumericValue  *int64          `json:"numeric_value,omitempty"`
	NumericTotal  *int64          `json:"numeric_total,omitempty"`
}

// securityScanResult is one scanner x variant x subject entry from a model's
// security scan report.
type securityScanResult struct {
	Scanner   string               `json:"scanner"`
	Variant   *string              `json:"variant"`
	Status    string               `json:"status"`
	ScannedAt *string              `json:"scanned_at"`
	Summary   string               `json:"summary"`
	Subject   securityScanSubject  `json:"subject"`
	Metrics   []securityScanMetric `json:"metrics"`
}

// securityScanReport is the per-model report stored in security-scans.json,
// exported verbatim by the model-validation API.
type securityScanReport struct {
	SchemaVersion int                  `json:"schema_version"`
	ModelID       string               `json:"model_id"`
	ScanResults   []securityScanResult `json:"scan_results"`
}

// knownSecurityScanSchemaVersions lists the report schema versions this loader
// understands. Unknown versions skip the model's report (with a log) rather
// than storing data this code may map incorrectly.
var knownSecurityScanSchemaVersions = map[int]bool{1: true, 2: true}

var securityScanMetricKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// knownSecurityScanSubjectKinds lists the accepted subject.kind values.
var knownSecurityScanSubjectKinds = map[string]bool{
	"model":          true,
	"model_revision": true,
	"artifact":       true,
}

// parseSecurityScanFile reads and parses a security-scans.json file.
func parseSecurityScanFile(filePath string) (*securityScanReport, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open security scans file %s: %v", filePath, err)
	}

	var report securityScanReport
	if err := json.Unmarshal(data, &report); err != nil {
		return nil, fmt.Errorf("failed to parse security scans report: %v", err)
	}

	return &report, nil
}

// validate mirrors the producer-side qualifier rules: unknown schema_version
// or malformed entries skip the whole model's report (diagnostics, not a
// crash), so contract drift surfaces at load time instead of in the dashboard.
func (r *securityScanReport) validate(expectedModelID string) error {
	if !knownSecurityScanSchemaVersions[r.SchemaVersion] {
		return fmt.Errorf("unknown schema_version %d", r.SchemaVersion)
	}
	if strings.TrimSpace(r.ModelID) == "" {
		return fmt.Errorf("missing required model_id")
	}
	// The report lives in the model's directory; the directory cache matches
	// case-insensitively, so a case-only difference is accepted here too.
	if !strings.EqualFold(r.ModelID, expectedModelID) {
		return fmt.Errorf("model_id %q does not match metadata id %q", r.ModelID, expectedModelID)
	}
	for i, result := range r.ScanResults {
		if strings.TrimSpace(result.Scanner) == "" {
			return fmt.Errorf("scan_results[%d]: missing scanner", i)
		}
		if strings.TrimSpace(result.Status) == "" {
			return fmt.Errorf("scan_results[%d]: missing status", i)
		}
		if !knownSecurityScanSubjectKinds[result.Subject.Kind] {
			return fmt.Errorf("scan_results[%d]: unknown subject.kind %q", i, result.Subject.Kind)
		}
		if result.ScannedAt != nil {
			if _, err := time.Parse(time.RFC3339, *result.ScannedAt); err != nil {
				return fmt.Errorf("scan_results[%d]: scanned_at %q is not RFC 3339: %v", i, *result.ScannedAt, err)
			}
		}
		for j, metric := range result.Metrics {
			if strings.TrimSpace(metric.Label) == "" {
				return fmt.Errorf("scan_results[%d].metrics[%d]: missing label", i, j)
			}
			if metric.Key != nil && (len(*metric.Key) > 64 || !securityScanMetricKeyPattern.MatchString(*metric.Key)) {
				return fmt.Errorf("scan_results[%d].metrics[%d]: invalid key", i, j)
			}
			if metric.NumericValue != nil && *metric.NumericValue < 0 {
				return fmt.Errorf("scan_results[%d].metrics[%d]: negative numeric_value", i, j)
			}
			if metric.NumericTotal != nil && *metric.NumericTotal < 0 {
				return fmt.Errorf("scan_results[%d].metrics[%d]: negative numeric_total", i, j)
			}
			var value any
			decoder := json.NewDecoder(bytes.NewReader(metric.Value))
			decoder.UseNumber()
			if err := decoder.Decode(&value); err != nil {
				return fmt.Errorf("scan_results[%d].metrics[%d]: invalid value: %w", i, j, err)
			}
			switch value.(type) {
			case string, json.Number:
				// Retain metric.Value unchanged to preserve producer numeric precision.
			default:
				return fmt.Errorf("scan_results[%d].metrics[%d]: value must be a string or number", i, j)
			}
		}
	}
	return nil
}

// securityScanExternalID builds the stable artifact identity for one scan
// result: scanner x variant x subject, scoped to the source-namespaced model
// name so identical reports from different sources never collide. Each
// component is written with a byte-length prefix so delimiters inside values
// cannot forge component boundaries. Variants are nullable; a tag distinguishes
// a missing variant from an explicitly empty one. Hashing the components keeps
// the identity within the 255-byte name and external_id column limits.
func securityScanExternalID(namespacedModelName string, result securityScanResult) string {
	variantTag, variant := "nil", ""
	if result.Variant != nil {
		variantTag, variant = "value", *result.Variant
	}
	parts := []string{
		namespacedModelName, result.Scanner, variantTag, variant,
		result.Subject.Kind, result.Subject.ID,
	}
	var id strings.Builder
	for _, part := range parts {
		id.WriteString(strconv.Itoa(len(part)))
		id.WriteByte(':')
		id.WriteString(part)
	}
	return fmt.Sprintf("security-scans-%x", sha256.Sum256([]byte(id.String())))
}

// createSecurityScanArtifact creates one security-scan-reports metrics
// artifact per scan result. The export's per-row data is carried in
// customProperties; the nested metrics[] array is stored as raw JSON bytes.
// The scan-specific conversion in mapToMetricsArtifact base64-encodes those
// bytes directly, so one decode of the MetadataStructValue property yields
// the original metrics array with the lower_is_better tri-state intact.
func createSecurityScanArtifact(namespacedModelName string, report securityScanReport, result securityScanResult, typeID int32) *dbmodels.CatalogMetricsArtifactImpl {
	externalID := securityScanExternalID(namespacedModelName, result)
	artifactName := externalID

	now := time.Now().UnixMilli()
	createTime := now
	updateTime := now
	if result.ScannedAt != nil {
		if scannedAt, err := time.Parse(time.RFC3339, *result.ScannedAt); err == nil {
			createTime = scannedAt.UnixMilli()
			updateTime = scannedAt.UnixMilli()
		}
	}

	properties := []models.Properties{}
	customProps := []models.Properties{}

	stringProp := func(name, value string) {
		if value != "" {
			customProps = append(customProps, models.Properties{Name: name, StringValue: &value})
		}
	}
	stringProp("scanner", result.Scanner)
	stringProp("status", result.Status)
	if result.Variant != nil {
		// variant is nullable in the export; a present value is preserved,
		// an absent one is simply omitted.
		variant := *result.Variant
		customProps = append(customProps, models.Properties{Name: "variant", StringValue: &variant})
	}
	if result.ScannedAt != nil {
		// kept as the RFC 3339 string the model-validation API emits
		scannedAt := *result.ScannedAt
		customProps = append(customProps, models.Properties{Name: "scanned_at", StringValue: &scannedAt})
	}
	stringProp("summary", result.Summary)
	stringProp("subject.kind", result.Subject.Kind)
	stringProp("subject.id", result.Subject.ID)
	stringProp("subject.label", result.Subject.Label)
	customProps = append(customProps, models.Properties{Name: "schema_version", IntValue: new(int32(report.SchemaVersion))})

	if len(result.Metrics) > 0 {
		if encoded, err := json.Marshal(result.Metrics); err == nil {
			metricsJSON := encoded
			customProps = append(customProps, models.Properties{Name: "metrics", ByteValue: &metricsJSON})
		} else {
			glog.Warningf("%s: failed to marshal metrics: %v", artifactName, err)
		}
	}

	return &dbmodels.CatalogMetricsArtifactImpl{
		TypeID: &typeID,
		Attributes: &dbmodels.CatalogMetricsArtifactAttributes{
			Name:                     &artifactName,
			ExternalID:               &externalID,
			CreateTimeSinceEpoch:     &createTime,
			LastUpdateTimeSinceEpoch: &updateTime,
			MetricsType:              dbmodels.MetricsTypeSecurityScanReports,
		},
		Properties:       &properties,
		CustomProperties: &customProps,
	}
}

type PerformanceMetricsLoader struct {
	path                  []string
	modelRepo             dbmodels.CatalogModelRepository
	metricsArtifactRepo   dbmodels.CatalogMetricsArtifactRepository
	modelTypeID           int32
	metricsArtifactTypeID int32
	// Cache of lowercase model ID -> directory path for case-insensitive lookups
	modelDirCache map[string]string
}

// UpdateRepos replaces the loader's cached repository references and type IDs
// after a database reconnect. Safe to call from the OnBecomeLeader callback:
// the elector drains all previous leader callbacks before invoking a new one,
// so this always runs before NotifyLeader starts any leader-mode loading.
func (pml *PerformanceMetricsLoader) UpdateRepos(modelRepo dbmodels.CatalogModelRepository, metricsArtifactRepo dbmodels.CatalogMetricsArtifactRepository, typeMap map[string]int32) error {
	modelTypeID, exists := typeMap[service.CatalogModelTypeName]
	if !exists {
		return fmt.Errorf("CatalogModel type not found in type map")
	}
	metricsArtifactTypeID, exists := typeMap[service.CatalogMetricsArtifactTypeName]
	if !exists {
		return fmt.Errorf("CatalogMetricsArtifact type not found in type map")
	}
	pml.modelRepo = modelRepo
	pml.metricsArtifactRepo = metricsArtifactRepo
	pml.modelTypeID = modelTypeID
	pml.metricsArtifactTypeID = metricsArtifactTypeID
	return nil
}

func NewPerformanceMetricsLoader(path []string, modelRepo dbmodels.CatalogModelRepository, metricsArtifactRepo dbmodels.CatalogMetricsArtifactRepository, typeMap map[string]int32) (*PerformanceMetricsLoader, error) {
	if len(path) == 0 {
		glog.Info("No performance metrics path provided, skipping performance metrics loading")
		return nil, nil
	}

	// Check if path exists
	for _, p := range path {
		if _, err := os.Stat(p); os.IsNotExist(err) {
			glog.Warningf("Performance metrics path %s does not exist, skipping performance metrics loading", p)
			return nil, nil
		}
	}

	glog.Infof("Loading performance metrics data from %s", path)

	// Get the TypeID for CatalogModel from the type map
	modelTypeID, exists := typeMap[service.CatalogModelTypeName]
	if !exists {
		return nil, fmt.Errorf("CatalogModel type not found in type map")
	}
	glog.V(2).Infof("Using catalog model type ID: %d", modelTypeID)

	// Get the TypeID for CatalogMetricsArtifact from the type map
	metricsArtifactTypeID, exists := typeMap[service.CatalogMetricsArtifactTypeName]
	if !exists {
		return nil, fmt.Errorf("CatalogMetricsArtifact type not found in type map")
	}
	glog.V(2).Infof("Using metrics artifact type ID: %d", metricsArtifactTypeID)

	loader := &PerformanceMetricsLoader{
		path:                  path,
		modelRepo:             modelRepo,
		metricsArtifactRepo:   metricsArtifactRepo,
		modelTypeID:           modelTypeID,
		metricsArtifactTypeID: metricsArtifactTypeID,
		modelDirCache:         make(map[string]string),
	}

	// Build the model directory cache once during initialization
	if err := loader.buildModelDirCache(); err != nil {
		return nil, fmt.Errorf("failed to build model directory cache: %v", err)
	}

	return loader, nil
}

// buildModelDirCache scans directories once and builds a cache of lowercase model ID -> directory path
func (pml *PerformanceMetricsLoader) buildModelDirCache() error {
	modelCount := 0
	for _, rootPath := range pml.path {
		err := filepath.Walk(rootPath, func(dirPath string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}

			// Skip if not a directory
			if !info.IsDir() {
				return nil
			}

			// Check if this directory contains metadata.json
			metadataPath := filepath.Join(dirPath, "metadata.json")
			if _, err := os.Stat(metadataPath); os.IsNotExist(err) {
				return nil // Skip directories without metadata.json
			}

			// Read and parse metadata.json to extract the model ID
			metadataData, err := os.ReadFile(metadataPath)
			if err != nil {
				glog.Warningf("Failed to read metadata file %s: %v", metadataPath, err)
				return nil // Continue with other directories
			}

			// Parse metadata to extract the model ID for lookup
			metadata, err := parseMetadataJSON(metadataData)
			if err != nil {
				glog.Warningf("Failed to parse metadata file %s: %v", metadataPath, err)
				return nil // Continue with other directories
			}

			// Add to cache (lowercase key for case-insensitive matching)
			cacheKey := strings.ToLower(metadata.ID)
			if existing, ok := pml.modelDirCache[cacheKey]; ok {
				glog.Warningf("Case-insensitive cache collision: %q (dir: %s) overwrites existing entry (dir: %s)", metadata.ID, dirPath, existing)
			} else {
				modelCount++
			}
			pml.modelDirCache[cacheKey] = dirPath
			glog.V(3).Infof("Cached model directory: %s -> %s", metadata.ID, dirPath)

			return nil
		})

		if err != nil {
			return fmt.Errorf("failed to walk directory %s: %v", rootPath, err)
		}
	}

	glog.Infof("Built model directory cache (%d models indexed)", modelCount)

	return nil
}

func (pml *PerformanceMetricsLoader) Load(ctx context.Context, record ModelProviderRecord) error {
	if pml == nil {
		return nil
	}

	attrs := record.Model.GetAttributes()
	if attrs == nil || attrs.Name == nil {
		return nil
	}

	// Namespaced name is source_id:model_name
	namespacedName := *attrs.Name
	// Resolve directory from cache: cache is keyed by lowercase metadata.ID (display name)
	displayName := strings.ToLower(DisplayNameFromStoredName(namespacedName))
	dirPath, found := pml.modelDirCache[displayName]
	if !found {
		glog.V(2).Infof("No performance metrics directory found for model %s", namespacedName)
		return nil
	}

	glog.V(2).Infof("Found cached directory for model %s: %s", namespacedName, dirPath)

	// Process this specific model directory using the cached path (use namespaced name for DB lookup)
	artifactsCreated, err := processModelDirectory(dirPath, pml.modelRepo, pml.metricsArtifactRepo, pml.modelTypeID, pml.metricsArtifactTypeID, namespacedName)
	if err != nil {
		return fmt.Errorf("failed to process metrics for model %s: %v", namespacedName, err)
	}

	if artifactsCreated > 0 {
		glog.Infof("Loaded %d performance metrics artifacts for model %s", artifactsCreated, namespacedName)
	}

	return nil
}

// processModelDirectory processes a single model directory containing metadata.json and metric files
// Only processes metrics for models that already exist in the database.
// namespacedModelName is the stored model name (sourceId:modelName) used for GetByName lookup.
func processModelDirectory(dirPath string, modelRepo dbmodels.CatalogModelRepository, metricsArtifactRepo dbmodels.CatalogMetricsArtifactRepository, modelTypeID int32, metricsArtifactTypeID int32, namespacedModelName string) (int, error) {
	// Read and parse metadata.json to extract the model ID
	metadataPath := filepath.Join(dirPath, "metadata.json")
	metadataData, err := os.ReadFile(metadataPath)
	if err != nil {
		return 0, fmt.Errorf("failed to read metadata file %s: %v", metadataPath, err)
	}

	// Parse metadata to extract the model ID for lookup
	metadata, err := parseMetadataJSON(metadataData)
	if err != nil {
		return 0, fmt.Errorf("failed to parse metadata file %s: %v", metadataPath, err)
	}

	// Check if the model already exists - only process metrics for existing models (look up by namespaced name)
	existingModel, err := modelRepo.GetByName(namespacedModelName)
	if err != nil {
		return 0, fmt.Errorf("failed to check for existing model: %v", err)
	}

	// Skip processing if model doesn't exist
	if existingModel == nil {
		glog.V(2).Infof("Model %s does not exist in database, skipping metrics processing", namespacedModelName)
		return 0, nil
	}

	// Enrich the model with metadata before processing metrics artifacts
	if err := enrichCatalogModelFromMetadata(existingModel, metadata, modelRepo); err != nil {
		glog.Warningf("Failed to enrich model %s with metadata: %v", namespacedModelName, err)
		// Continue processing - don't fail the whole operation
	}

	modelID := *existingModel.GetID()
	glog.V(2).Infof("Found existing model %s with ID %d, processing metrics", namespacedModelName, modelID)

	// Use batch processing for all artifacts
	return processModelArtifactsBatch(dirPath, modelID, metadata.ID, namespacedModelName, metadata.OverallAccuracy, metricsArtifactRepo, metricsArtifactTypeID)
}

// processModelArtifactsBatch processes all metric artifacts for a model in batch
// This reduces DB overhead by parsing, checking, and inserting in optimized phases.
// modelName is the unnamespaced metadata.ID used for report validation;
// namespacedModelName is the stored model name (sourceId:modelName) used for
// security scan artifact identity.
func processModelArtifactsBatch(dirPath string, modelID int32, modelName string, namespacedModelName string, overallAccuracy *float64, metricsArtifactRepo dbmodels.CatalogMetricsArtifactRepository, metricsArtifactTypeID int32) (int, error) {
	// Parse all metrics files
	var evaluationRecords []evaluationRecord
	var performanceRecords []performanceRecord
	var securityRecords []securityEvaluationRecord

	// Parse evaluation metrics if file exists
	evaluationsPath := filepath.Join(dirPath, "evaluations.ndjson")
	if _, err := os.Stat(evaluationsPath); err == nil {
		records, err := parseEvaluationFile(evaluationsPath)
		if err != nil {
			glog.Errorf("Failed to parse evaluations file for %s: %v", modelName, err)
		} else {
			// Legacy records without model_id are accepted for the aggregate
			// accuracy artifact. Explicitly mismatched records are rejected so
			// data from one model can never be attributed to another model.
			evaluationRecords = filterEvaluationRecordsForModel(records, modelName)
		}
	}

	// Parse performance metrics if file exists
	performancePath := filepath.Join(dirPath, "performance.ndjson")
	if _, err := os.Stat(performancePath); err == nil {
		records, err := parsePerformanceFile(performancePath)
		if err != nil {
			glog.Errorf("Failed to parse performance file for %s: %v", modelName, err)
		} else {
			performanceRecords = records
		}
	}

	// Parse security evaluation metrics if file exists
	securityPath := filepath.Join(dirPath, "security-evaluations.ndjson")
	if _, err := os.Stat(securityPath); err == nil {
		records, err := parseSecurityEvaluationFile(securityPath)
		if err != nil {
			glog.Errorf("Failed to parse security evaluations file for %s: %v", modelName, err)
		} else {
			securityRecords = records
		}
	}

	// Parse the security scan report if the file exists. Malformed reports or
	// unknown schema versions are logged and treated as having no current scans.
	// They never fail the whole load.
	var scanReport *securityScanReport
	scansPath := filepath.Join(dirPath, "security-scans.json")
	if _, err := os.Stat(scansPath); err == nil {
		report, err := parseSecurityScanFile(scansPath)
		if err != nil {
			glog.Errorf("Failed to parse security scans file for %s: %v", modelName, err)
		} else if err := report.validate(modelName); err != nil {
			glog.Warningf("Skipping security scans report for %s: %v", modelName, err)
		} else {
			scanReport = report
		}
	}

	totalRecords := len(evaluationRecords) + len(performanceRecords) + len(securityRecords)
	if scanReport != nil {
		totalRecords += len(scanReport.ScanResults)
	}

	// Bulk load all existing artifacts for this model and check in-memory
	// Single DB query to get ALL existing artifacts for this model
	existingArtifactsList, err := metricsArtifactRepo.List(dbmodels.CatalogMetricsArtifactListOptions{
		ParentResourceID: &modelID,
	})
	if err != nil {
		return 0, fmt.Errorf("failed to load existing artifacts for model: %v", err)
	}

	// Build in-memory map for O(1) lookups: external_id -> artifact
	existingArtifactsMap := make(map[string]dbmodels.CatalogMetricsArtifact, existingArtifactsList.Size)
	for _, artifact := range existingArtifactsList.Items {
		if artifact.GetAttributes() != nil && artifact.GetAttributes().ExternalID != nil {
			existingArtifactsMap[*artifact.GetAttributes().ExternalID] = artifact
		}
	}

	// Check which artifacts need to be created using the in-memory map
	artifactsToInsert := make([]*dbmodels.CatalogMetricsArtifactImpl, 0, totalRecords+len(evaluationRecords))

	// Check evaluation artifacts
	if len(evaluationRecords) > 0 {
		externalID := fmt.Sprintf("accuracy-metrics-model-%d", modelID)
		if existingArtifactsMap[externalID] == nil {
			artifact := createAccuracyMetricsArtifact(evaluationRecords, modelID, metricsArtifactTypeID, overallAccuracy, nil, nil)
			artifactsToInsert = append(artifactsToInsert, artifact)
		} else {
			glog.V(2).Infof("Accuracy metrics artifact already exists, skipping")
		}
	}

	// Preserve complete evaluation rows as individual artifacts for the
	// Evaluation Insights table and run history. The aggregate accuracy artifact
	// above remains unchanged for existing consumers.
	seenEvaluationIDs := make(map[string]bool, len(evaluationRecords))
	for _, evalRecord := range evaluationRecords {
		if err := evalRecord.validateDetailedEvaluation(modelName); err != nil {
			glog.Warningf("Evaluation record %q is not eligible for detailed serving: %v", evalRecord.ID, err)
			continue
		}
		if seenEvaluationIDs[evalRecord.ID] {
			glog.Warningf("Duplicate evaluation artifact ID %s in file, skipping", evalRecord.ID)
			continue
		}
		seenEvaluationIDs[evalRecord.ID] = true
		if existingArtifactsMap[evalRecord.ID] == nil {
			artifact := createEvaluationArtifact(evalRecord, metricsArtifactTypeID)
			artifactsToInsert = append(artifactsToInsert, artifact)
		} else {
			glog.V(2).Infof("Evaluation artifact %s already exists, skipping", evalRecord.ID)
		}
	}

	// Check performance artifacts
	for _, perfRecord := range performanceRecords {
		if existingArtifactsMap[perfRecord.ID] == nil {
			artifact := createPerformanceArtifact(perfRecord, modelID, metricsArtifactTypeID, nil, nil)
			artifactsToInsert = append(artifactsToInsert, artifact)
		} else {
			glog.V(2).Infof("Performance artifact %s already exists, skipping", perfRecord.ID)
		}
	}

	// Check security evaluation artifacts; deduplicate within the file before the DB check
	seenSecurityIDs := make(map[string]bool, len(securityRecords))
	for _, secRecord := range securityRecords {
		if seenSecurityIDs[secRecord.ID] {
			glog.Warningf("Duplicate security artifact ID %s in file, skipping", secRecord.ID)
			continue
		}
		seenSecurityIDs[secRecord.ID] = true
		if existingArtifactsMap[secRecord.ID] == nil {
			artifact := createSecurityArtifact(secRecord, modelID, metricsArtifactTypeID, nil, nil)
			artifactsToInsert = append(artifactsToInsert, artifact)
		} else {
			glog.V(2).Infof("Security artifact %s already exists, skipping", secRecord.ID)
		}
	}

	// Refresh security scan artifacts in place: their scanner x variant x subject
	// identity stays the same when a rescan changes the result.
	var currentScanIDs []string
	if scanReport != nil {
		seenScanIDs := make(map[string]bool, len(scanReport.ScanResults))
		for _, scanResult := range scanReport.ScanResults {
			externalID := securityScanExternalID(namespacedModelName, scanResult)
			if seenScanIDs[externalID] {
				glog.Warningf("Duplicate security scan artifact ID %s in file, skipping", externalID)
				continue
			}
			seenScanIDs[externalID] = true
			currentScanIDs = append(currentScanIDs, externalID)
			artifact := createSecurityScanArtifact(namespacedModelName, *scanReport, scanResult, metricsArtifactTypeID)
			if existing := existingArtifactsMap[externalID]; existing != nil {
				artifact.ID = existing.GetID()
				if _, err := metricsArtifactRepo.Save(artifact, &modelID); err != nil {
					return 0, fmt.Errorf("failed to update security scan artifact %s: %w", externalID, err)
				}
			} else {
				artifactsToInsert = append(artifactsToInsert, artifact)
			}
		}
	}

	// Batch insert all new artifacts using BatchSave
	// Convert to slice of interface type for BatchSave
	artifactsToSave := make([]dbmodels.CatalogMetricsArtifact, len(artifactsToInsert))
	for i, artifact := range artifactsToInsert {
		artifactsToSave[i] = artifact
	}

	created := 0
	if len(artifactsToSave) > 0 {
		savedArtifacts, err := metricsArtifactRepo.BatchSave(artifactsToSave, &modelID)
		if err != nil {
			return 0, fmt.Errorf("failed to batch save artifacts: %v", err)
		}
		created = len(savedArtifacts)
	}

	// Reconcile even when there were no input rows. A missing, empty, or invalid
	// report must not leave old scans serving as current results.
	if err := metricsArtifactRepo.DeleteObsoleteSecurityScans(modelID, currentScanIDs); err != nil {
		return created, fmt.Errorf("failed to delete obsolete security scans for model %s: %w", modelName, err)
	}
	return created, nil
}

// parseEvaluationFile reads and parses an evaluations.ndjson file
func parseEvaluationFile(filePath string) ([]evaluationRecord, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open evaluation file %s: %v", filePath, err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	evaluationRecords := []evaluationRecord{}

	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}

		var evalRecord evaluationRecord
		if err := json.Unmarshal([]byte(line), &evalRecord); err != nil {
			glog.Errorf("Failed to parse evaluation record: %v", err)
			continue
		}

		evaluationRecords = append(evaluationRecords, evalRecord)
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("error reading evaluation file: %v", err)
	}

	return evaluationRecords, nil
}

// parsePerformanceFile reads and parses a performance.ndjson file
func parsePerformanceFile(filePath string) ([]performanceRecord, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open performance file %s: %v", filePath, err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	performanceRecords := []performanceRecord{}

	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}

		var perfRecord performanceRecord
		if err := json.Unmarshal([]byte(line), &perfRecord); err != nil {
			glog.Errorf("Failed to parse performance record: %v", err)
			continue
		}

		performanceRecords = append(performanceRecords, perfRecord)
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("error reading performance file: %v", err)
	}

	return performanceRecords, nil
}

// createAccuracyMetricsArtifact creates a single metrics artifact from all evaluation records
func createAccuracyMetricsArtifact(evalRecords []evaluationRecord, modelID int32, typeID int32, overallAccuracy *float64, existingID *int32, existingCreateTime *int64) *dbmodels.CatalogMetricsArtifactImpl {
	artifactName := fmt.Sprintf("accuracy-metrics-model-%d", modelID)
	externalID := fmt.Sprintf("accuracy-metrics-model-%d", modelID)

	// Use existing create time if provided, otherwise find from evaluation records
	createTime := existingCreateTime
	var updateTime *int64

	for _, evalRecord := range evalRecords {
		if existingCreateTime == nil {
			if createdAtFloat, ok := evalRecord.CustomProperties["created_at"].(float64); ok {
				createdAt := int64(createdAtFloat)
				if createTime == nil || createdAt < *createTime {
					createTime = &createdAt
				}
			}
		}
		if updatedAtFloat, ok := evalRecord.CustomProperties["updated_at"].(float64); ok {
			updatedAt := int64(updatedAtFloat)
			if updateTime == nil || updatedAt > *updateTime {
				updateTime = &updatedAt
			}
		}
		delete(evalRecord.CustomProperties, "updated_at")
		delete(evalRecord.CustomProperties, "created_at")
	}

	// Properties can be empty or contain general metadata
	properties := []models.Properties{}

	// Create custom properties - simple mapping of benchmark_name to score_value.
	// Deduplicate by benchmark name: if multiple evaluation records share the same
	// benchmark, keep the last score encountered. This prevents DB constraint violations
	// on the (artifact_id, name, is_custom_property) composite primary key.
	benchmarkScores := make(map[string]float64, len(evalRecords))
	for _, evalRecord := range evalRecords {
		score, ok := evalRecord.CustomProperties["score"].(float64)
		if !ok && evalRecord.Result != nil {
			score = *evalRecord.Result
			ok = true
		}
		if ok {
			if _, duplicate := benchmarkScores[evalRecord.Benchmark]; duplicate {
				glog.Warningf("Duplicate benchmark %q for model %d, using latest score", evalRecord.Benchmark, modelID)
			}
			benchmarkScores[evalRecord.Benchmark] = score
		}
	}

	customProperties := make([]models.Properties, 0, len(benchmarkScores)+1)
	for benchmark, score := range benchmarkScores {
		customProperties = append(customProperties, models.Properties{
			Name:        benchmark,
			DoubleValue: &score,
		})
	}

	// Add overall_average custom property from metadata.json overall_accuracy field
	if overallAccuracy != nil {
		customProperties = append(customProperties, models.Properties{
			Name:        "overall_average",
			DoubleValue: overallAccuracy,
		})
	}

	// Create the metrics artifact with metricsType set to accuracy-metrics
	metricsArtifact := &dbmodels.CatalogMetricsArtifactImpl{
		ID:     existingID, // Use existing ID if updating
		TypeID: &typeID,
		Attributes: &dbmodels.CatalogMetricsArtifactAttributes{
			Name:                     &artifactName,
			ExternalID:               &externalID,
			CreateTimeSinceEpoch:     createTime,
			LastUpdateTimeSinceEpoch: updateTime,
			MetricsType:              dbmodels.MetricsTypeAccuracy,
		},
		Properties:       &properties,
		CustomProperties: &customProperties,
	}

	return metricsArtifact
}

// createEvaluationArtifact creates one evaluation-metrics artifact per complete
// evaluations.ndjson record so callers can filter, paginate, and order run
// history without losing record-level metadata.
func createEvaluationArtifact(evalRecord evaluationRecord, typeID int32) *dbmodels.CatalogMetricsArtifactImpl {
	artifactName := fmt.Sprintf("evaluation-%s", evalRecord.ID)
	properties := []models.Properties{}
	customProperties := make([]models.Properties, 0, len(evalRecord.CustomProperties))

	for key, value := range evalRecord.CustomProperties {
		if key == "created_at" || key == "updated_at" || value == nil {
			continue
		}

		property := models.Properties{Name: key}
		switch typedValue := value.(type) {
		case string:
			property.StringValue = &typedValue
		case float64:
			property.DoubleValue = &typedValue
		case bool:
			property.BoolValue = &typedValue
		case json.Number:
			if intValue, err := typedValue.Int64(); err == nil {
				property.SetInt64Value(intValue)
			} else if doubleValue, err := typedValue.Float64(); err == nil {
				property.DoubleValue = &doubleValue
			} else {
				stringValue := typedValue.String()
				property.StringValue = &stringValue
			}
		default:
			encoded, err := json.Marshal(typedValue)
			if err != nil {
				stringValue := fmt.Sprintf("%v", typedValue)
				property.StringValue = &stringValue
			} else {
				stringValue := string(encoded)
				property.StringValue = &stringValue
			}
		}
		customProperties = append(customProperties, property)
	}

	return &dbmodels.CatalogMetricsArtifactImpl{
		TypeID: &typeID,
		Attributes: &dbmodels.CatalogMetricsArtifactAttributes{
			Name:                     &artifactName,
			ExternalID:               &evalRecord.ID,
			CreateTimeSinceEpoch:     evalRecord.CreatedAt,
			LastUpdateTimeSinceEpoch: evalRecord.UpdatedAt,
			MetricsType:              dbmodels.MetricsTypeEvaluation,
		},
		Properties:       &properties,
		CustomProperties: &customProperties,
	}
}

// createPerformanceArtifact creates a metrics artifact from performance record
func createPerformanceArtifact(perfRecord performanceRecord, modelID int32, typeID int32, existingID *int32, existingCreateTime *int64) *dbmodels.CatalogMetricsArtifactImpl {
	// Create artifact name (must be unique per artifact)
	artifactName := fmt.Sprintf("performance-%s", perfRecord.ID)

	// Use existing create time if provided, otherwise extract from custom properties
	createTime := existingCreateTime
	var updateTime *int64

	if existingCreateTime == nil {
		if createdAtNum, ok := perfRecord.CustomProperties["created_at"].(json.Number); ok {
			createdAt, err := createdAtNum.Int64()
			if err == nil {
				createTime = &createdAt
			} else {
				glog.Warningf("%s: invalid created_at value: %v", artifactName, err)
			}
		}
	}
	if createTime == nil {
		createTime = new(time.Now().UnixMilli())
	}

	if updatedAtNum, ok := perfRecord.CustomProperties["updated_at"].(json.Number); ok {
		updatedAt, err := updatedAtNum.Int64()
		if err == nil {
			updateTime = &updatedAt
		} else {
			glog.Warningf("%s: invalid updated_at value: %v", artifactName, err)
		}
	}
	if updateTime == nil {
		updateTime = new(time.Now().UnixMilli())
	}
	delete(perfRecord.CustomProperties, "updated_at")
	delete(perfRecord.CustomProperties, "created_at")

	// Properties can be empty - all data goes in custom properties
	properties := []models.Properties{}

	// Create custom properties - simple mapping of all performance data
	customProperties := []models.Properties{}

	// Add all fields from the performance record as custom properties
	for key, value := range perfRecord.CustomProperties {
		prop := models.Properties{Name: key}

		// Handle different value types
		switch v := value.(type) {
		case string:
			prop.StringValue = &v
		case float64:
			prop.DoubleValue = &v
		case int64:
			prop.SetInt64Value(v)
		case int:
			intVal := int32(v)
			prop.IntValue = &intVal
		case bool:
			prop.BoolValue = &v
		case json.Number:
			if n, err := v.Int64(); err == nil {
				prop.SetInt64Value(n)
			} else if f, err := v.Float64(); err == nil {
				prop.DoubleValue = &f
			} else {
				// This shouldn't happen, but convert it to a string if it does.
				strVal := v.String()
				prop.StringValue = &strVal
			}
		default:
			// Convert other types to string representation
			strVal := fmt.Sprintf("%v", v)
			prop.StringValue = &strVal
		}

		customProperties = append(customProperties, prop)
	}

	// Create the metrics artifact with metricsType set to performance-metrics
	metricsArtifact := &dbmodels.CatalogMetricsArtifactImpl{
		ID:     existingID, // Use existing ID if updating
		TypeID: &typeID,
		Attributes: &dbmodels.CatalogMetricsArtifactAttributes{
			Name:                     &artifactName,
			ExternalID:               &perfRecord.ID,
			CreateTimeSinceEpoch:     createTime,
			LastUpdateTimeSinceEpoch: updateTime,
			MetricsType:              dbmodels.MetricsTypePerformance,
		},
		Properties:       &properties,
		CustomProperties: &customProperties,
	}

	return metricsArtifact
}

// parseSecurityEvaluationFile reads and parses a security-evaluations.ndjson file
func parseSecurityEvaluationFile(filePath string) ([]securityEvaluationRecord, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to open security evaluation file %s: %v", filePath, err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	securityRecords := []securityEvaluationRecord{}

	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}

		var secRecord securityEvaluationRecord
		if err := json.Unmarshal([]byte(line), &secRecord); err != nil {
			glog.Errorf("Failed to parse security evaluation record: %v", err)
			continue
		}

		securityRecords = append(securityRecords, secRecord)
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("error reading security evaluation file: %v", err)
	}

	return securityRecords, nil
}

// createSecurityArtifact creates a metrics artifact from a security evaluation record
func createSecurityArtifact(secRecord securityEvaluationRecord, modelID int32, typeID int32, existingID *int32, existingCreateTime *int64) *dbmodels.CatalogMetricsArtifactImpl {
	artifactName := fmt.Sprintf("security-%s", secRecord.ID)

	createTime := existingCreateTime
	var updateTime *int64

	if existingCreateTime == nil {
		if createdAtNum, ok := secRecord.CustomProperties["created_at"].(json.Number); ok {
			createdAt, err := createdAtNum.Int64()
			if err == nil {
				createTime = &createdAt
			} else {
				glog.Warningf("%s: invalid created_at value: %v", artifactName, err)
			}
		}
	}
	if createTime == nil {
		createTime = new(time.Now().UnixMilli())
	}

	if updatedAtNum, ok := secRecord.CustomProperties["updated_at"].(json.Number); ok {
		updatedAt, err := updatedAtNum.Int64()
		if err == nil {
			updateTime = &updatedAt
		} else {
			glog.Warningf("%s: invalid updated_at value: %v", artifactName, err)
		}
	}
	if updateTime == nil {
		updateTime = new(time.Now().UnixMilli())
	}
	delete(secRecord.CustomProperties, "updated_at")
	delete(secRecord.CustomProperties, "created_at")

	properties := []models.Properties{}
	customProperties := []models.Properties{}

	for key, value := range secRecord.CustomProperties {
		prop := models.Properties{Name: key}

		switch v := value.(type) {
		case string:
			prop.StringValue = &v
		case float64:
			prop.DoubleValue = &v
		case int64:
			prop.SetInt64Value(v)
		case int:
			intVal := int32(v)
			prop.IntValue = &intVal
		case bool:
			prop.BoolValue = &v
		case json.Number:
			if n, err := v.Int64(); err == nil {
				prop.SetInt64Value(n)
			} else if f, err := v.Float64(); err == nil {
				prop.DoubleValue = &f
			} else {
				strVal := v.String()
				prop.StringValue = &strVal
			}
		default:
			strVal := fmt.Sprintf("%v", v)
			prop.StringValue = &strVal
		}

		customProperties = append(customProperties, prop)
	}

	metricsArtifact := &dbmodels.CatalogMetricsArtifactImpl{
		ID:     existingID,
		TypeID: &typeID,
		Attributes: &dbmodels.CatalogMetricsArtifactAttributes{
			Name:                     &artifactName,
			ExternalID:               &secRecord.ID,
			CreateTimeSinceEpoch:     createTime,
			LastUpdateTimeSinceEpoch: updateTime,
			MetricsType:              dbmodels.MetricsTypeSecurityMetrics,
		},
		Properties:       &properties,
		CustomProperties: &customProperties,
	}

	return metricsArtifact
}

// enrichCatalogModelFromMetadata updates CatalogModel with additional fields from metadata.json
func enrichCatalogModelFromMetadata(existingModel dbmodels.CatalogModel, metadata metadataJSON, modelRepo dbmodels.CatalogModelRepository) error {
	// Build custom properties to add/update
	var customProperties []models.Properties

	if metadata.Size != nil && *metadata.Size != "" {
		customProperties = append(customProperties, models.Properties{
			Name:             "size",
			StringValue:      metadata.Size,
			IsCustomProperty: true,
		})
	}

	if metadata.TensorType != nil && *metadata.TensorType != "" {
		customProperties = append(customProperties, models.Properties{
			Name:             "tensor_type",
			StringValue:      metadata.TensorType,
			IsCustomProperty: true,
		})
	}

	if metadata.VariantGroupID != nil && *metadata.VariantGroupID != "" {
		customProperties = append(customProperties, models.Properties{
			Name:             "variant_group_id",
			StringValue:      metadata.VariantGroupID,
			IsCustomProperty: true,
		})
	}

	if metadata.MinVRAMGB != nil {
		customProperties = append(customProperties, models.Properties{
			Name:             "min_vram_gb",
			DoubleValue:      metadata.MinVRAMGB,
			IsCustomProperty: true,
		})
	}

	if metadata.ModelcarImageSize != nil {
		customProperties = append(customProperties, models.Properties{
			Name:             "modelcar_image_size",
			DoubleValue:      metadata.ModelcarImageSize,
			IsCustomProperty: true,
		})
	}

	if len(customProperties) == 0 {
		return nil // Nothing to update
	}

	// Merge new custom properties into the model, new values overwrite existing ones with same name.
	newNames := make(map[string]struct{}, len(customProperties))
	for _, p := range customProperties {
		newNames[p.Name] = struct{}{}
	}
	impl, ok := existingModel.(*dbmodels.CatalogModelImpl)
	if !ok {
		return fmt.Errorf("unexpected model type %T", existingModel)
	}
	if impl.CustomProperties == nil {
		impl.CustomProperties = &customProperties
	} else {
		filtered := (*impl.CustomProperties)[:0]
		for _, p := range *impl.CustomProperties {
			if _, overwritten := newNames[p.Name]; !overwritten {
				filtered = append(filtered, p)
			}
		}
		merged := append(filtered, customProperties...)
		impl.CustomProperties = &merged
	}

	// Save the updated model
	_, err := modelRepo.Save(existingModel)
	if err != nil {
		return fmt.Errorf("failed to save enriched model: %v", err)
	}

	glog.V(2).Infof("Enriched model %s with %d custom properties", *existingModel.GetAttributes().Name, len(customProperties))
	return nil
}
