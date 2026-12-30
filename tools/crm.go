package tools

import (
	"context"
	"fmt"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"vietelite_mcp_go/db"
	"vietelite_mcp_go/logger"
)

// RegisterCRMTools registers CRM & admissions tools (opportunities, tasks, call handovers).
func RegisterCRMTools(s *server.MCPServer) {
	s.AddTool(
		mcp.NewTool("get_opportunity_detail",
			mcp.WithDescription("Retrieves full detail of a CRM opportunity: stage, prospect student profile, tags, stage notes, and first-session care history."),
			mcp.WithNumber("opportunity_id", mcp.Required(), mcp.Description("Opportunity ID")),
		),
		handleGetOpportunityDetail,
	)

	s.AddTool(
		mcp.NewTool("list_crm_tasks",
			mcp.WithDescription("Lists CRM consultant tasks (crm_tasks), filterable by assignee, status, priority, lead, or opportunity."),
			mcp.WithNumber("assigned_to", mcp.Description("Filter by assigned staff/account ID")),
			mcp.WithString("status", mcp.Description("Filter by task status (e.g., pending, completed, snoozed, cancelled)")),
			mcp.WithString("priority", mcp.Description("Filter by priority (e.g., low, medium, high, urgent)")),
			mcp.WithNumber("lead_id", mcp.Description("Filter by Lead ID")),
			mcp.WithNumber("opportunity_id", mcp.Description("Filter by Opportunity ID")),
			mcp.WithNumber("limit", mcp.Description("Max tasks returned (default 50, max 200)")),
		),
		handleListCRMTasks,
	)

	s.AddTool(
		mcp.NewTool("list_call_handovers",
			mcp.WithDescription("Lists CRM call handovers (crm_call_handovers), filterable by center, status, receiver, handler, or customer phone."),
			mcp.WithNumber("center_id", mcp.Description("Filter by center ID")),
			mcp.WithString("status", mcp.Description("Filter by handover status")),
			mcp.WithNumber("receiver_id", mcp.Description("Filter by receiver account ID")),
			mcp.WithNumber("handler_id", mcp.Description("Filter by handler account ID")),
			mcp.WithString("phone", mcp.Description("Filter by customer phone (exact or partial match)")),
			mcp.WithNumber("limit", mcp.Description("Max handovers returned (default 50, max 200)")),
		),
		handleListCallHandovers,
	)
}

func handleGetOpportunityDetail(ctx context.Context, r mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	start := time.Now()
	oppID := r.GetInt("opportunity_id", 0)
	if oppID <= 0 {
		res := errorResult(fmt.Errorf("missing or invalid required parameter \"opportunity_id\""))
		logger.LogToolCall("get_opportunity_detail", "", time.Since(start), fmt.Errorf("invalid opportunity_id"))
		return res, nil
	}

	pool, err := db.GetPool("crm")
	if err != nil {
		res := errorResult(err)
		logger.LogToolCall("get_opportunity_detail", fmt.Sprintf("opp=%d", oppID), time.Since(start), err)
		return res, nil
	}

	headerQuery := `
		SELECT
			o.id, o.tracking_code, o.lead_id, o.prospect_student_id,
			o.student_name, o.student_dob, o.grade, o.school,
			o.center_id, o.course_id, o.subject_key, o.goal,
			o.pipeline_id, o.current_stage_id,
			ps.name AS current_stage_name, ps.code AS current_stage_code,
			o.assigned_to, o.status, o.paused_at,
			o.first_session_care_status, o.initial_result, o.note,
			o.deposit_invoice_id, o.final_invoice_id,
			o.contact_attempt_count, o.stage_contact_attempt_count,
			o.current_failure_code, o.lost_reason_id, o.lost_note,
			o.stage_entered_at, o.created_at, o.updated_at
		FROM crm_opportunities o
		LEFT JOIN crm_pipeline_stages ps ON o.current_stage_id = ps.id
		WHERE o.id = ?
	`
	headerRows, err := pool.QueryContext(ctx, headerQuery, oppID)
	if err != nil {
		res := errorResult(err)
		logger.LogToolCall("get_opportunity_detail", fmt.Sprintf("opp=%d", oppID), time.Since(start), err)
		return res, nil
	}
	defer headerRows.Close()

	headerList, err := rowsToMaps(headerRows)
	if err != nil || len(headerList) == 0 {
		if err == nil {
			err = fmt.Errorf("opportunity not found with ID %d", oppID)
		}
		res := errorResult(err)
		logger.LogToolCall("get_opportunity_detail", fmt.Sprintf("opp=%d", oppID), time.Since(start), err)
		return res, nil
	}
	oppInfo := headerList[0]

	// Prospect student profile (if linked)
	var prospectStudent any = nil
	if psIDVal, ok := oppInfo["prospect_student_id"]; ok && psIDVal != nil {
		psRows, err := pool.QueryContext(ctx, `
			SELECT id, name, first_name, last_name, dob, grade, school, identity_student_id, lead_id, created_at, updated_at
			FROM crm_prospect_students
			WHERE id = ?
		`, psIDVal)
		if err == nil {
			psList, _ := rowsToMaps(psRows)
			psRows.Close()
			if len(psList) > 0 {
				prospectStudent = psList[0]
			}
		}
	}

	// Tags attached to this opportunity
	tagRows, err := pool.QueryContext(ctx, `
		SELECT t.id AS tag_id, t.name, t.code, t.mutex_group, t.scope, ot.tagged_by, ot.created_at
		FROM crm_opportunity_tags ot
		JOIN crm_tags t ON ot.tag_id = t.id
		WHERE ot.opportunity_id = ?
		ORDER BY ot.created_at DESC
	`, oppID)
	var tags []map[string]any
	if err == nil {
		tags, _ = rowsToMaps(tagRows)
		tagRows.Close()
	}

	// Stage notes (replaces deprecated crm_internal_notes)
	noteRows, err := pool.QueryContext(ctx, `
		SELECT n.id, n.author_id, n.kind, n.content, n.stage_id, n.stage_log_id, n.operation_id, n.created_at
		FROM crm_opportunity_stage_notes n
		WHERE n.opportunity_id = ?
		ORDER BY n.created_at DESC
		LIMIT 50
	`, oppID)
	var stageNotes []map[string]any
	if err == nil {
		stageNotes, _ = rowsToMaps(noteRows)
		noteRows.Close()
	}

	// First-session care history
	careRows, err := pool.QueryContext(ctx, `
		SELECT id, actor_id, first_session_id, status, note, created_at
		FROM crm_first_session_care_history
		WHERE opportunity_id = ?
		ORDER BY created_at DESC
		LIMIT 50
	`, oppID)
	var careHistory []map[string]any
	if err == nil {
		careHistory, _ = rowsToMaps(careRows)
		careRows.Close()
	}

	logger.LogToolCall("get_opportunity_detail", fmt.Sprintf("opp=%d tags=%d notes=%d care=%d", oppID, len(tags), len(stageNotes), len(careHistory)), time.Since(start), nil)
	return mcp.NewToolResultStructuredOnly(map[string]any{
		"opportunityId":           oppID,
		"opportunity":             oppInfo,
		"prospectStudent":         prospectStudent,
		"tags":                    tags,
		"stageNotes":              stageNotes,
		"firstSessionCareHistory": careHistory,
	}), nil
}

func handleListCRMTasks(ctx context.Context, r mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	start := time.Now()
	assignedTo := r.GetInt("assigned_to", 0)
	status := r.GetString("status", "")
	priority := r.GetString("priority", "")
	leadID := r.GetInt("lead_id", 0)
	oppID := r.GetInt("opportunity_id", 0)
	limit := clampLimit(r.GetInt("limit", defaultLimit))

	pool, err := db.GetPool("crm")
	if err != nil {
		res := errorResult(err)
		logger.LogToolCall("list_crm_tasks", "", time.Since(start), err)
		return res, nil
	}

	whereClause := "WHERE 1=1"
	var params []any

	if assignedTo > 0 {
		whereClause += " AND t.assigned_to = ?"
		params = append(params, assignedTo)
	}
	if status != "" {
		whereClause += " AND t.status = ?"
		params = append(params, status)
	}
	if priority != "" {
		whereClause += " AND t.priority = ?"
		params = append(params, priority)
	}
	if leadID > 0 {
		whereClause += " AND t.lead_id = ?"
		params = append(params, leadID)
	}
	if oppID > 0 {
		whereClause += " AND t.opportunity_id = ?"
		params = append(params, oppID)
	}

	query := fmt.Sprintf(`
		SELECT
			t.id, t.assigned_to, t.task_type, t.title, t.description,
			t.due_at, t.status, t.priority, t.snoozed_until, t.snooze_reason,
			t.completed_at, t.completed_by, t.completion_note,
			t.lead_id, t.opportunity_id, t.assessment_id, t.channel,
			t.created_at, t.updated_at
		FROM crm_tasks t
		%s
		ORDER BY t.due_at ASC, t.id DESC
		LIMIT ?
	`, whereClause)
	params = append(params, limit)

	rows, err := pool.QueryContext(ctx, query, params...)
	if err != nil {
		res := errorResult(err)
		logger.LogToolCall("list_crm_tasks", "", time.Since(start), err)
		return res, nil
	}
	defer rows.Close()

	tasks, err := rowsToMaps(rows)
	if err != nil {
		res := errorResult(err)
		logger.LogToolCall("list_crm_tasks", "", time.Since(start), err)
		return res, nil
	}

	logger.LogToolCall("list_crm_tasks", fmt.Sprintf("count=%d", len(tasks)), time.Since(start), nil)
	return mcp.NewToolResultStructuredOnly(map[string]any{
		"count": len(tasks),
		"tasks": tasks,
	}), nil
}

func handleListCallHandovers(ctx context.Context, r mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	start := time.Now()
	centerID := r.GetInt("center_id", 0)
	status := r.GetString("status", "")
	receiverID := r.GetInt("receiver_id", 0)
	handlerID := r.GetInt("handler_id", 0)
	phone := r.GetString("phone", "")
	limit := clampLimit(r.GetInt("limit", defaultLimit))

	pool, err := db.GetPool("crm")
	if err != nil {
		res := errorResult(err)
		logger.LogToolCall("list_call_handovers", "", time.Since(start), err)
		return res, nil
	}

	whereClause := "WHERE 1=1"
	var params []any

	if centerID > 0 {
		whereClause += " AND h.center_id = ?"
		params = append(params, centerID)
	}
	if status != "" {
		whereClause += " AND h.status = ?"
		params = append(params, status)
	}
	if receiverID > 0 {
		whereClause += " AND h.receiver_id = ?"
		params = append(params, receiverID)
	}
	if handlerID > 0 {
		whereClause += " AND h.handler_id = ?"
		params = append(params, handlerID)
	}
	if phone != "" {
		whereClause += " AND h.phone LIKE ?"
		params = append(params, "%"+phone+"%")
	}

	query := fmt.Sprintf(`
		SELECT
			h.id, h.code, h.phone, h.customer_name, h.center_id,
			h.content, h.receiver_id, h.status, h.handler_id, h.handler_role,
			h.class_id, h.class_code, h.lead_id, h.opportunity_id,
			h.is_existing_customer, h.customer_current_stage,
			h.handed_over_at, h.resolved_at, h.resolution_note,
			h.created_at, h.updated_at
		FROM crm_call_handovers h
		%s
		ORDER BY h.created_at DESC
		LIMIT ?
	`, whereClause)
	params = append(params, limit)

	rows, err := pool.QueryContext(ctx, query, params...)
	if err != nil {
		res := errorResult(err)
		logger.LogToolCall("list_call_handovers", "", time.Since(start), err)
		return res, nil
	}
	defer rows.Close()

	handovers, err := rowsToMaps(rows)
	if err != nil {
		res := errorResult(err)
		logger.LogToolCall("list_call_handovers", "", time.Since(start), err)
		return res, nil
	}

	logger.LogToolCall("list_call_handovers", fmt.Sprintf("count=%d", len(handovers)), time.Since(start), nil)
	return mcp.NewToolResultStructuredOnly(map[string]any{
		"count":     len(handovers),
		"handovers": handovers,
	}), nil
}
