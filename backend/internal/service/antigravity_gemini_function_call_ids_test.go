//go:build unit && !red_old

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEnsureGeminiFunctionCallIDs_FillsAndPairsMissingIDs(t *testing.T) {
	body := []byte(`{"contents":[
		{"role":"user","parts":[{"text":"list files twice"}]},
		{"role":"model","parts":[
			{"functionCall":{"name":"run_command","args":{"cmd":"ls"}},"thoughtSignature":"sig"},
			{"functionCall":{"name":"run_command","args":{"cmd":"pwd"}}},
			{"functionCall":{"name":"read_file","args":{"path":"a"}}}
		]},
		{"role":"user","parts":[
			{"functionResponse":{"name":"read_file","response":{"ok":true}}},
			{"functionResponse":{"name":"run_command","response":{"out":"a b"}}},
			{"functionResponse":{"name":"run_command","response":{"out":"/tmp"}}}
		]}
	]}`)

	parts := geminiPartsOf(t, ensureGeminiFunctionCallIDs(body))

	call1, call2, call3 := idOf(parts[1][0], "functionCall"), idOf(parts[1][1], "functionCall"), idOf(parts[1][2], "functionCall")
	require.NotEmpty(t, call1)
	require.NotEmpty(t, call2)
	require.NotEmpty(t, call3)
	require.NotEqual(t, call1, call2)
	require.Equal(t, "sig", parts[1][0]["thoughtSignature"])

	require.Equal(t, call3, idOf(parts[2][0], "functionResponse"))
	require.Equal(t, call1, idOf(parts[2][1], "functionResponse"))
	require.Equal(t, call2, idOf(parts[2][2], "functionResponse"))
}

func TestEnsureGeminiFunctionCallIDs_KeepsExistingIDsAndIsStable(t *testing.T) {
	body := []byte(`{"contents":[
		{"role":"model","parts":[{"functionCall":{"id":"toolu_1","name":"run_command","args":{}}}]},
		{"role":"user","parts":[{"functionResponse":{"id":"toolu_1","name":"run_command","response":{}}}]},
		{"role":"model","parts":[{"functionCall":{"name":"run_command","args":{}}}]},
		{"role":"user","parts":[{"functionResponse":{"name":"run_command","response":{}}}]}
	]}`)

	first := ensureGeminiFunctionCallIDs(body)
	parts := geminiPartsOf(t, first)
	require.Equal(t, "toolu_1", idOf(parts[0][0], "functionCall"))
	require.Equal(t, "toolu_1", idOf(parts[1][0], "functionResponse"))
	require.NotEmpty(t, idOf(parts[2][0], "functionCall"))
	require.Equal(t, idOf(parts[2][0], "functionCall"), idOf(parts[3][0], "functionResponse"))

	// Same history must produce the same ids on every turn (prompt caching).
	require.Equal(t, string(first), string(ensureGeminiFunctionCallIDs(body)))
}

func TestEnsureGeminiFunctionCallIDs_PreservesLargeArguments(t *testing.T) {
	body := []byte(`{"contents":[{"role":"model","parts":[{"functionCall":{"name":"lookup","args":{"id":9007199254740993}}}]}]}`)
	withID := ensureGeminiFunctionCallIDs(body)
	require.Contains(t, string(withID), "9007199254740993")
	require.NotEmpty(t, idOf(geminiPartsOf(t, withID)[0][0], "functionCall"))
}

func TestEnsureGeminiFunctionCallIDs_NoFunctionCallUnchanged(t *testing.T) {
	body := []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	require.Equal(t, string(body), string(ensureGeminiFunctionCallIDs(body)))
}
