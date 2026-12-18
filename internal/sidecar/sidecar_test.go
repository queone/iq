package sidecar

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// writeTestState writes a state file into the fake HOME used by the test.
func writeTestState(t *testing.T, home, modelID string, port, pid int) {
	t.Helper()
	runDir := filepath.Join(home, ".config", "iq", "run")
	if err := os.MkdirAll(runDir, 0755); err != nil {
		t.Fatalf("mkdir run dir: %v", err)
	}
	state := &State{
		Tier:    "infer",
		Model:   modelID,
		PID:     pid,
		Port:    port,
		Started: "2025-01-01T00:00:00Z",
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		t.Fatalf("marshal state: %v", err)
	}
	slug := ModelSlug(modelID)
	path := filepath.Join(runDir, slug+".json")
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatalf("write state file: %v", err)
	}
}

// TestNextAvailablePortSkipsDeadPIDs verifies that state files with dead PIDs
// do not reserve ports — their ports are immediately reusable.
//
//gavel:serial sets HOME
func TestNextAvailablePortSkipsDeadPIDs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// Write a state file with a dead PID. PID 99999999 is astronomically
	// unlikely to exist on any real system.
	const deadPID = 99999999
	writeTestState(t, home, "org/dead-model", PortBase, deadPID)

	port, err := NextAvailablePort()
	if err != nil {
		t.Fatalf("NextAvailablePort: %v", err)
	}
	// Dead state must not reserve PortBase — it should be returned as available.
	if port != PortBase {
		t.Errorf("got port %d, want %d (dead PID should not block port)", port, PortBase)
	}
}

// TestNextAvailablePortRespectsLivePIDs verifies that a state file with a live
// PID (the current process) does reserve its port.
//
//gavel:serial sets HOME
func TestNextAvailablePortRespectsLivePIDs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// Write a state with the current process's PID — guaranteed alive.
	writeTestState(t, home, "org/live-model", PortBase, os.Getpid())

	port, err := NextAvailablePort()
	if err != nil {
		t.Fatalf("NextAvailablePort: %v", err)
	}
	// Live state must block PortBase; next port should be PortBase+1.
	if port != PortBase+1 {
		t.Errorf("got port %d, want %d (live PID should block port)", port, PortBase+1)
	}
}

// TestNextAvailablePortMixedStates verifies the combination: one live state
// (blocks its port) and one dead state (does not block its port).
//
//gavel:serial sets HOME
func TestNextAvailablePortMixedStates(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	writeTestState(t, home, "org/live-model", PortBase, os.Getpid())
	writeTestState(t, home, "org/dead-model", PortBase+1, 99999999)

	port, err := NextAvailablePort()
	if err != nil {
		t.Fatalf("NextAvailablePort: %v", err)
	}
	// PortBase is blocked (live). PortBase+1 is free (dead PID).
	if port != PortBase+1 {
		t.Errorf("got port %d, want %d", port, PortBase+1)
	}
}

// ── InferArgs ─────────────────────────────────────────────────────────────────

func TestInferArgsWithoutTemplateArgs(t *testing.T) {
	t.Parallel()

	got := InferArgs("/models/snap", 27001, "")
	want := []string{"-m", "mlx_lm", "server", "--model", "/models/snap", "--port", "27001", "--host", "127.0.0.1"}
	if !slices.Equal(got, want) {
		t.Fatalf("InferArgs = %q, want %q", got, want)
	}
}

func TestInferArgsWithTemplateArgs(t *testing.T) {
	t.Parallel()

	got := InferArgs("/models/snap", 27002, `{"enable_thinking":false}`)
	want := []string{"-m", "mlx_lm", "server", "--model", "/models/snap", "--port", "27002", "--host", "127.0.0.1", "--chat-template-args", `{"enable_thinking":false}`}
	if !slices.Equal(got, want) {
		t.Fatalf("InferArgs = %q, want %q", got, want)
	}
}

// ── IsVisionModel ─────────────────────────────────────────────────────────────

func writeModelConfig(t *testing.T, cfg string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfg), 0644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestIsVisionModelAcceptsUnifiedTextConfig(t *testing.T) {
	t.Parallel()

	dir := writeModelConfig(t, `{"model_type":"qwen3_5","text_config":{"hidden_size":1},"vision_config":{"depth":1}}`)
	if IsVisionModel(dir) {
		t.Error("a unified checkpoint with text_config must not be refused")
	}
}

func TestIsVisionModelRefusesKnownTypesAndVisionOnlyKeys(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"known type with text_config": `{"model_type":"llava","text_config":{},"vision_config":{}}`,
		"vision keys, no text_config": `{"model_type":"qwen2_5_vl","vision_config":{}}`,
		"vision tower only":           `{"model_type":"custom","vision_tower":"clip"}`,
	}
	for name, cfg := range cases {
		if !IsVisionModel(writeModelConfig(t, cfg)) {
			t.Errorf("%s: expected refusal", name)
		}
	}
}

func TestIsVisionModelAcceptsPlainTextAndUnreadableConfigs(t *testing.T) {
	t.Parallel()

	if IsVisionModel(writeModelConfig(t, `{"model_type":"qwen3","hidden_size":1}`)) {
		t.Error("plain text model refused")
	}
	if IsVisionModel(t.TempDir()) {
		t.Error("missing config.json must defer to mlx_lm")
	}
	if IsVisionModel(writeModelConfig(t, `{not json`)) {
		t.Error("unparsable config.json must defer to mlx_lm")
	}
}
