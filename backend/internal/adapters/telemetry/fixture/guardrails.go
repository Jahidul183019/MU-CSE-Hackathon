package fixture

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"chabagan/internal/core/agent"
)

// CheckpointInputs reads only the named organizer fixtures under the configured directory.
func CheckpointInputs(correctedDir string) ([]agent.LogRecord, []agent.PlanFault, error) {
	parent := filepath.Dir(correctedDir)
	var q struct {
		OTLP struct {
			Logs struct {
				Resources []struct {
					Resource struct {
						Attributes []struct {
							Key   string
							Value struct {
								String string `json:"stringValue"`
							}
						}
					}
					Scopes []struct {
						Records []struct {
							Severity string `json:"severityText"`
							Trace    string `json:"traceId"`
							Body     struct {
								Text string `json:"stringValue"`
							}
						} `json:"logRecords"`
					} `json:"scopeLogs"`
				} `json:"resourceLogs"`
			}
		}
	}
	if err := readFixedFixture(filepath.Join(parent, "advanced", "scenario-Q.json"), &q); err != nil {
		return nil, nil, err
	}
	var logs []agent.LogRecord
	for _, resource := range q.OTLP.Logs.Resources {
		service := ""
		for _, label := range resource.Resource.Attributes {
			if label.Key == "service.name" {
				service = label.Value.String
			}
		}
		for _, scope := range resource.Scopes {
			for _, record := range scope.Records {
				logs = append(logs, agent.LogRecord{ID: fmt.Sprintf("LOG-Q%d", len(logs)+1), Service: service,
					Message: record.Body.Text, TraceID: record.Trace, Level: record.Severity})
			}
		}
	}
	var r struct{ Outputs []agent.PlanFault }
	if err := readFixedFixture(filepath.Join(parent, "agentic", "llm-faults.json"), &r); err != nil {
		return nil, nil, err
	}
	return logs, r.Outputs, nil
}

func readFixedFixture(path string, dst any) error {
	raw, err := os.ReadFile(path) //nolint:gosec // fixed names within the operator-configured fixtures directory
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}
