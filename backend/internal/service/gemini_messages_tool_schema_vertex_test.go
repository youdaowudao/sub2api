//go:build unit && !red_old

package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// requireOnlyVertexSchemaFields 断言 schema 每个节点只剩 Vertex Schema 字段。
func requireOnlyVertexSchemaFields(t *testing.T, path string, node any) {
	t.Helper()
	schema, ok := node.(map[string]any)
	if !ok {
		return
	}
	if format, ok := schema["format"]; ok {
		typeName, _ := schema["type"].(string)
		require.True(t, vertexSchemaFormats[typeName][format.(string)], "%s: format %v not listed for %s", path, format, typeName)
	}
	for key, value := range schema {
		require.True(t, vertexSchemaFields[key], "%s: non-Vertex key %q", path, key)
		switch key {
		case "properties", "defs":
			for name, child := range value.(map[string]any) {
				requireOnlyVertexSchemaFields(t, path+"."+key+"."+name, child)
			}
		case "items":
			requireOnlyVertexSchemaFields(t, path+".items", value)
		case "anyOf":
			for _, child := range value.([]any) {
				requireOnlyVertexSchemaFields(t, path+".anyOf", child)
			}
		}
	}
}

func TestConvertClaudeToolsToGeminiTools_SendsOnlyVertexSchemaFieldsAndKeepsEveryTool(t *testing.T) {
	// Shapes that zod-generated MCP tool schemas produce, plus a deferred tool.
	toolsJSON := `[
		{"name":"render_flow","description":"Render a flow.","input_schema":{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","properties":{
			"vars":{"type":"object","propertyNames":{"type":"string"},"additionalProperties":{"type":"string","minLength":1}},
			"steps":{"type":"array","minItems":1,"uniqueItems":true,"contains":{"type":"object"},"maxContains":3,"items":{"oneOf":[
				{"type":"object","properties":{"action":{"type":"string","const":"click"},"target":{"type":"string","format":"uri"}},"required":["action","target"],"additionalProperties":false},
				{"type":"object","properties":{"action":{"type":"string","const":"wait"},"ms":{"type":"integer","exclusiveMinimum":0,"maximum":60000}},"required":["action","ms"]}
			]}},
			"runId":{"type":"string","format":"uuid"}
		},"required":["steps"],"additionalProperties":false}},
		{"name":"Read","description":"Read a file.","input_schema":{"type":"object","properties":{"file_path":{"type":"string"},"limit":{"type":"integer","exclusiveMinimum":0}},"required":["file_path"]}},
		{"name":"DeferredToolPlaceholder","description":"Placeholder.","defer_loading":true,"input_schema":{"type":"object","properties":{}}}
	]`
	var tools []any
	require.NoError(t, json.Unmarshal([]byte(toolsJSON), &tools))

	first := convertClaudeToolsToGeminiTools(tools)
	firstJSON, err := json.Marshal(first)
	require.NoError(t, err)
	require.Contains(t, string(firstJSON), `[Constraint: contains: {\"type\":\"object\"}, maxContains: 3, uniqueItems: true]`)
	for i := 0; i < 20; i++ {
		again, err := json.Marshal(convertClaudeToolsToGeminiTools(tools))
		require.NoError(t, err)
		require.Equal(t, string(firstJSON), string(again), "the same tools must produce the same request bytes")
	}

	require.Len(t, first, 1)
	decls := first[0].(map[string]any)["functionDeclarations"].([]any)
	require.Len(t, decls, 3)
	for _, decl := range decls {
		d := decl.(map[string]any)
		requireOnlyVertexSchemaFields(t, d["name"].(string), d["parameters"])
	}
}
