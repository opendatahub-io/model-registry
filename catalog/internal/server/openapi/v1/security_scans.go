package v1

import (
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/kubeflow/hub/catalog/internal/catalog/modelcatalog/models"
	model "github.com/kubeflow/hub/catalog/pkg/openapi"
)

// securityScanResponse unwraps the stored artifact metadata into a scan result.
func securityScanResponse(artifact *model.CatalogMetricsArtifact) (model.SecurityScan, error) {
	if artifact == nil || artifact.MetricsType != string(models.MetricsTypeSecurityScanReports) {
		return model.SecurityScan{}, fmt.Errorf("expected a security scan metrics artifact")
	}
	props := artifact.CustomProperties
	stringProperty := func(name string) *string {
		if prop := props[name].MetadataStringValue; prop != nil {
			return &prop.StringValue
		}
		return nil
	}
	stringValue := func(name string) string {
		if value := stringProperty(name); value != nil {
			return *value
		}
		return ""
	}
	scan := model.SecurityScan{
		Status:  stringValue("status"),
		Scanner: stringValue("scanner"),
		Summary: stringValue("summary"),
		Subject: model.SecurityScanSubject{
			Id:    stringValue("subject.id"),
			Kind:  stringValue("subject.kind"),
			Label: stringValue("subject.label"),
		},
		Variant:   *model.NewNullableString(stringProperty("variant")),
		ScannedAt: *model.NewNullableString(stringProperty("scanned_at")),
		Metrics:   []model.SecurityScanMetric{},
	}
	if prop := props["metrics"].MetadataStructValue; prop != nil {
		data, err := base64.StdEncoding.DecodeString(prop.StructValue)
		if err != nil {
			return model.SecurityScan{}, fmt.Errorf("decode security scan metrics: %w", err)
		}
		var metrics []struct {
			Label         string          `json:"label"`
			Value         json.RawMessage `json:"value"`
			LowerIsBetter *bool           `json:"lower_is_better"`
			Key           *string         `json:"key"`
			NumericValue  *int64          `json:"numeric_value"`
			NumericTotal  *int64          `json:"numeric_total"`
		}
		if err := json.Unmarshal(data, &metrics); err != nil {
			return model.SecurityScan{}, fmt.Errorf("parse security scan metrics: %w", err)
		}
		for _, metric := range metrics {
			var value string
			if err := json.Unmarshal(metric.Value, &value); err != nil {
				// Keep numeric precision when formatting producer values as strings.
				var number json.Number
				if err := json.Unmarshal(metric.Value, &number); err != nil {
					return model.SecurityScan{}, fmt.Errorf("parse security scan metric %q value: %w", metric.Label, err)
				}
				value = number.String()
			}
			scanMetric := model.SecurityScanMetric{
				Label: metric.Label, Value: value,
				LowerIsBetter: *model.NewNullableBool(metric.LowerIsBetter),
			}
			if metric.Key != nil {
				scanMetric.SetKey(*metric.Key)
			}
			if metric.NumericValue != nil {
				scanMetric.SetNumericValue(*metric.NumericValue)
			}
			if metric.NumericTotal != nil {
				scanMetric.SetNumericTotal(*metric.NumericTotal)
			}
			scan.Metrics = append(scan.Metrics, scanMetric)
		}
	}
	return scan, nil
}
