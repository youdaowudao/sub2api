//go:build unit

package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCleanToolSchema_KeepsOnlyVertexSchemaFields(t *testing.T) {
	tests := []struct {
		name   string
		schema string
		want   string
	}{
		{
			name:   "record with propertyNames",
			schema: `{"type":"object","propertyNames":{"type":"string"},"additionalProperties":{"type":"string"}}`,
			want:   `{"type":"OBJECT","description":"[Constraint: propertyNames: {\"type\":\"string\"}]"}`,
		},
		{
			name:   "discriminated union oneOf becomes anyOf",
			schema: `{"oneOf":[{"type":"object","properties":{"action":{"type":"string","const":"click"}}},{"type":"object","properties":{"action":{"type":"string","const":"type"}}}]}`,
			want:   `{"anyOf":[{"type":"OBJECT","properties":{"action":{"type":"STRING","enum":["click"]}}},{"type":"OBJECT","properties":{"action":{"type":"STRING","enum":["type"]}}}]}`,
		},
		{
			name:   "oneOf next to anyOf is dropped into the description",
			schema: `{"anyOf":[{"type":"string"}],"oneOf":[{"type":"number"}]}`,
			want:   `{"anyOf":[{"type":"STRING"}],"description":"[Constraint: oneOf: [{\"type\":\"number\"}]]"}`,
		},
		{
			name:   "only listed formats survive",
			schema: `{"type":"object","properties":{"url":{"type":"string","format":"uri"},"id":{"type":"string","format":"uuid","description":"Row id."},"day":{"type":"string","format":"date"},"at":{"type":"string","format":"date-time"},"n":{"type":"integer","format":"int64"},"x":{"type":"number","format":"double"},"wrongType":{"type":"integer","format":"float"},"untyped":{"format":"date"}}}`,
			want: `{"type":"OBJECT","properties":{` +
				`"url":{"type":"STRING","description":"[Constraint: format: uri]"},` +
				`"id":{"type":"STRING","description":"Row id. [Constraint: format: uuid]"},` +
				`"day":{"type":"STRING","format":"date"},` +
				`"at":{"type":"STRING","format":"date-time"},` +
				`"n":{"type":"INTEGER","format":"int64"},` +
				`"x":{"type":"NUMBER","format":"double"},` +
				`"wrongType":{"type":"INTEGER","description":"[Constraint: format: float]"},` +
				`"untyped":{"description":"[Constraint: format: date]"}}}`,
		},
		{
			name:   "conditional and composition keywords",
			schema: `{"type":"object","description":"Pick one.","properties":{"a":{"type":"string"}},"if":{"required":["a"]},"then":{"required":["b"]},"else":{"required":["c"]},"not":{"required":["d"]},"allOf":[{"required":["a"]}],"dependentSchemas":{"a":{"required":["b"]}}}`,
			want: `{"type":"OBJECT","properties":{"a":{"type":"STRING"}},"description":"Pick one. [Constraint: ` +
				`allOf: [{\"required\":[\"a\"]}], dependentSchemas: {\"a\":{\"required\":[\"b\"]}}, else: {\"required\":[\"c\"]}, ` +
				`if: {\"required\":[\"a\"]}, not: {\"required\":[\"d\"]}, then: {\"required\":[\"b\"]}]"}`,
		},
		{
			name:   "array and number constraints nested under items",
			schema: `{"type":"array","items":{"type":"number","minimum":0,"maximum":10,"multipleOf":0.5,"exclusiveMaximum":10},"prefixItems":[{"type":"string"}],"contains":{"type":"number"},"uniqueItems":true}`,
			want: `{"type":"ARRAY","items":{"type":"NUMBER","minimum":0,"maximum":10,"description":"[Constraint: exclusiveMaximum: 10, multipleOf: 0.5]"},` +
				`"description":"[Constraint: contains: {\"type\":\"number\"}, prefixItems: [{\"type\":\"string\"}], uniqueItems: true]"}`,
		},
		{
			name:   "properties named like keywords stay",
			schema: `{"type":"object","properties":{"not":{"type":"boolean"},"format":{"type":"string"},"propertyNames":{"type":"array","items":{"type":"string"}}},"required":["not"]}`,
			want:   `{"type":"OBJECT","properties":{"not":{"type":"BOOLEAN"},"format":{"type":"STRING"},"propertyNames":{"type":"ARRAY","items":{"type":"STRING"}}},"required":["not"]}`,
		},
		{
			name:   "meta keywords are dropped without a hint",
			schema: `{"type":"string","$comment":"internal","title":"Name","nullable":true,"default":"x","example":"y","pattern":"^a"}`,
			want:   `{"type":"STRING","title":"Name","nullable":true,"default":"x","example":"y","pattern":"^a"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var schema any
			require.NoError(t, json.Unmarshal([]byte(tt.schema), &schema))
			got, err := json.Marshal(cleanToolSchema(schema))
			require.NoError(t, err)
			require.JSONEq(t, tt.want, string(got))
		})
	}
}

func TestCleanToolSchema_FillsItemsForArraysMissingAnItemsSchema(t *testing.T) {
	tests := []struct {
		name   string
		schema string
		want   string
	}{
		{
			name:   "missing items",
			schema: `{"type":"array"}`,
			want:   `{"type":"ARRAY","items":{"type":"STRING"}}`,
		},
		{
			name:   "prefixItems only",
			schema: `{"type":"array","prefixItems":[{"type":"string"},{"type":"string"},{}]}`,
			want: `{"type":"ARRAY","items":{"type":"STRING"},` +
				`"description":"[Constraint: prefixItems: [{\"type\":\"string\"},{\"type\":\"string\"},{}]]"}`,
		},
		{
			name:   "array form items",
			schema: `{"type":"array","items":[{"type":"string"},{"type":"integer"}]}`,
			want: `{"type":"ARRAY","items":{"type":"STRING"},` +
				`"description":"[Constraint: items: [{\"type\":\"string\"},{\"type\":\"integer\"}]]"}`,
		},
		{
			name:   "empty items object",
			schema: `{"type":"array","items":{}}`,
			want:   `{"type":"ARRAY","items":{"type":"STRING"}}`,
		},
		{
			name:   "nullable array type",
			schema: `{"type":["array","null"]}`,
			want:   `{"type":"ARRAY","items":{"type":"STRING"}}`,
		},
		{
			name:   "existing items schema is preserved",
			schema: `{"type":"array","items":{"type":"number"}}`,
			want:   `{"type":"ARRAY","items":{"type":"NUMBER"}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var schema any
			require.NoError(t, json.Unmarshal([]byte(tt.schema), &schema))
			got, err := json.Marshal(cleanToolSchema(schema))
			require.NoError(t, err)
			require.JSONEq(t, tt.want, string(got))
		})
	}
}

func TestCleanToolSchema_FillsNestedArrayItemsForTupleToolParameters(t *testing.T) {
	schema := `{
		"type":"object",
		"properties":{
			"query":{
				"type":"object",
				"properties":{
					"where":{
						"type":"array",
						"prefixItems":[{"type":"number"}],
						"items":{
							"type":"array",
							"prefixItems":[{"type":"string"},{"type":"string"}]
						}
					}
				}
			}
		}
	}`

	var decoded any
	require.NoError(t, json.Unmarshal([]byte(schema), &decoded))
	cleaned, ok := cleanToolSchema(decoded).(map[string]any)
	require.True(t, ok)

	properties := cleaned["properties"].(map[string]any)
	query := properties["query"].(map[string]any)["properties"].(map[string]any)
	where := query["where"].(map[string]any)
	require.Equal(t, "ARRAY", where["type"])

	// The reported failure was properties[query].properties[where].items.items:
	// after prefixItems is dropped, both array levels still need an items schema.
	whereItems, ok := where["items"].(map[string]any)
	require.True(t, ok, "where.items must be an object schema")
	require.Equal(t, "ARRAY", whereItems["type"])
	whereItemsItems, ok := whereItems["items"].(map[string]any)
	require.True(t, ok, "where.items.items must be an object schema")
	require.Equal(t, "STRING", whereItemsItems["type"], "where.items.items must use the fallback schema")

	for name, node := range map[string]any{"where": where, "where.items": whereItems} {
		nodeSchema := node.(map[string]any)
		require.NotContains(t, nodeSchema, "prefixItems")
		require.Contains(t, nodeSchema["description"], "prefixItems", "%s should keep the dropped tuple constraint", name)
	}
}
