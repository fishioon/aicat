package mcpserver

import (
	"context"
	"encoding/json"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func listResultsForProtocol(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		result, err := next(ctx, method, req)
		if err != nil {
			return result, err
		}
		versioned, ok := req.(interface{ ProtocolVersion() string })
		if !ok || versioned.ProtocolVersion() >= "2026-07-28" {
			return result, nil
		}
		switch result := result.(type) {
		case *mcp.ListToolsResult:
			for i, tool := range result.Tools {
				if schema, ok := tool.OutputSchema.(*jsonschema.Schema); ok && schema.Type != "object" {
					legacy := *tool
					legacy.OutputSchema = nil
					result.Tools[i] = &legacy
				}
			}
		case *mcp.CallToolResult:
			if raw, ok := result.StructuredContent.(json.RawMessage); ok && len(raw) > 0 && raw[0] != '{' {
				result.StructuredContent = nil
			}
		}
		return result, nil
	}
}
