package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad(t *testing.T) {
	tests := []struct {
		name     string
		file     string // config.toml contents; "" = no file
		env      map[string]string
		wantErr  bool
		wantName string
		wantLog  string
	}{
		{name: "no file: defaults", wantName: "App Finance", wantLog: "info"},
		{name: "valid file overrides the defaults", file: "log_level = \"debug\"\n", wantName: "App Finance", wantLog: "debug"},
		{name: "env overrides the file", file: "log_level = \"debug\"\n", env: map[string]string{"LOG_LEVEL": "warn"},
			wantName: "App Finance", wantLog: "warn"},
		// A partly decoded file must not leak into the defaults the error path uses.
		{name: "malformed file: error plus clean defaults", file: "display_name = \"Otra\"\nlog_level = [",
			wantErr: true, wantName: "App Finance", wantLog: "info"},
		{name: "malformed file still honors env", file: "log_level = [", env: map[string]string{"DISPLAY_NAME": "Dev"},
			wantErr: true, wantName: "Dev", wantLog: "info"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			for _, k := range []string{"DISPLAY_NAME", "LOG_LEVEL"} {
				t.Setenv(k, "") // empty = not set for overrideFromEnv
			}
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			if tt.file != "" {
				if err := os.WriteFile(filepath.Join(dir, configFile), []byte(tt.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			cfg, err := Load()
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if cfg == nil {
				t.Fatal("Load returned a nil config")
			}
			if cfg.DisplayName != tt.wantName || cfg.LogLevel != tt.wantLog {
				t.Fatalf("config = {DisplayName: %q, LogLevel: %q}, want {%q, %q}", cfg.DisplayName, cfg.LogLevel, tt.wantName, tt.wantLog)
			}
		})
	}
}
