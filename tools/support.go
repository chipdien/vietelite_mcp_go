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

// RegisterSupportTools registers internal support ticket inspection tools.
func RegisterSupportTools(s *server.MCPServer) {
	s.AddTool(
		mcp.NewTool("list_support_tickets",
			mcp.WithDescription("Lists internal support tickets (ve26_support_tickets), filterable by status, priority, module, center, or assignee."),
			mcp.WithString("status", mcp.Description("Filter by ticket status")),
			mcp.WithString("priority", mcp.Description("Filter by ticket priority")),
			mcp.WithString("module", mcp.Description("Filter by system module")),
			mcp.WithNumber("center_id", mcp.Description("Filter by center ID")),
			mcp.WithNumber("assigned_to_id", mcp.Description("Filter by assigned staff account ID")),
			mcp.WithNumber("limit", mcp.Description("Max tickets returned (default 50, max 200)")),
		),
		handleListSupportTickets,
	)
}

func handleListSupportTickets(ctx context.Context, r mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	start := time.Now()
	status := r.GetString("status", "")
	priority := r.GetString("priority", "")
	module := r.GetString("module", "")
	centerID := r.GetInt("center_id", 0)
	assignedToID := r.GetInt("assigned_to_id", 0)
	limit := clampLimit(r.GetInt("limit", defaultLimit))

	pool, err := db.GetPool("identity")
	if err != nil {
		res := errorResult(err)
		logger.LogToolCall("list_support_tickets", "", time.Since(start), err)
		return res, nil
	}

	whereClause := "WHERE 1=1"
	var params []any

	if status != "" {
		whereClause += " AND t.status = ?"
		params = append(params, status)
	}
	if priority != "" {
		whereClause += " AND t.priority = ?"
		params = append(params, priority)
	}
	if module != "" {
		whereClause += " AND t.module = ?"
		params = append(params, module)
	}
	if centerID > 0 {
		whereClause += " AND t.center_id = ?"
		params = append(params, centerID)
	}
	if assignedToID > 0 {
		whereClause += " AND t.assigned_to_id = ?"
		params = append(params, assignedToID)
	}

	query := fmt.Sprintf(`
		SELECT
			t.id, t.ticket_code, t.title, t.module, t.ticket_type,
			t.priority, t.status, t.center_id,
			t.created_by_id, COALESCE(creator.fullname, '') AS created_by_name,
			t.assigned_to_id, COALESCE(assignee.fullname, '') AS assigned_to_name,
			t.resolution_note, t.resolved_at,
			t.created_at, t.updated_at
		FROM ve26_support_tickets t
		LEFT JOIN ve26_account creator ON t.created_by_id = creator.id
		LEFT JOIN ve26_account assignee ON t.assigned_to_id = assignee.id
		%s
		ORDER BY t.created_at DESC
		LIMIT ?
	`, whereClause)
	params = append(params, limit)

	rows, err := pool.QueryContext(ctx, query, params...)
	if err != nil {
		res := errorResult(err)
		logger.LogToolCall("list_support_tickets", "", time.Since(start), err)
		return res, nil
	}
	defer rows.Close()

	tickets, err := rowsToMaps(rows)
	if err != nil {
		res := errorResult(err)
		logger.LogToolCall("list_support_tickets", "", time.Since(start), err)
		return res, nil
	}

	logger.LogToolCall("list_support_tickets", fmt.Sprintf("count=%d", len(tickets)), time.Since(start), nil)
	return mcp.NewToolResultStructuredOnly(map[string]any{
		"count":   len(tickets),
		"tickets": tickets,
	}), nil
}
