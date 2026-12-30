package tools

import (
	"testing"

	"github.com/mark3labs/mcp-go/server"
)

func TestRegisterSupportTools(t *testing.T) {
	s := server.NewMCPServer("Test", "1.0.0")
	RegisterSupportTools(s)
}
