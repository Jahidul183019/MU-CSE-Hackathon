package workflow_test

import (
	"chabagan/internal/core/domain"
	"chabagan/internal/core/workflow"
)

func workflowAttr(id domain.IncidentID, v int) workflow.AttributeCmd {
	return workflow.AttributeCmd{IncidentID: id, Version: v, Decision: "confirmed", Note: "evidence reviewed", Actor: sre}
}

func planCmd(id domain.IncidentID, v int) workflow.PlanCmd {
	return workflow.PlanCmd{IncidentID: id, Version: v, Actor: sre}
}

func keys(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
