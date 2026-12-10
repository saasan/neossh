// Copyright 2025.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package services

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
)

func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("session logging is not supported on Windows")
	}
}

func listLogs(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "*.log"))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	return matches
}

func TestServerServiceSSH_SessionLogRecordsOutput(t *testing.T) {
	skipOnWindows(t)
	dir := filepath.Join(t.TempDir(), "ssh-logs")
	t.Setenv(SessionLogDirEnv, dir)

	repo := &mockServerRepository{}
	svc := &serverService{
		logger:           zap.NewNop().Sugar(),
		serverRepository: repo,
		newSSHCommand:    helperCommandFactory("session-output"),
	}
	if err := svc.SSH("web/prod"); err != nil {
		t.Fatalf("SSH returned error: %v", err)
	}

	logs := listLogs(t, dir)
	if len(logs) != 1 {
		t.Fatalf("expected 1 log file, got %v", logs)
	}
	if base := filepath.Base(logs[0]); !strings.HasPrefix(base, "web_prod_") {
		t.Errorf("expected log name to start with sanitized alias, got %q", base)
	}
	data, err := os.ReadFile(logs[0])
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	for _, want := range []string{"remote$ uname\nLinux\n", "Connection to web/prod closed.\n"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("log missing %q, got %q", want, data)
		}
	}

	fi, err := os.Stat(logs[0])
	if err != nil {
		t.Fatalf("stat log: %v", err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("expected log mode 0600, got %o", perm)
	}
	di, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if perm := di.Mode().Perm(); perm != 0o700 {
		t.Errorf("expected dir mode 0700, got %o", perm)
	}
}

func TestServerServiceSSH_SessionLogDisabled(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ssh-logs")
	t.Setenv(SessionLogDirEnv, "")

	svc := &serverService{
		logger:           zap.NewNop().Sugar(),
		serverRepository: &mockServerRepository{},
		newSSHCommand:    helperCommandFactory("session-output"),
	}
	if err := svc.SSH("example"); err != nil {
		t.Fatalf("SSH returned error: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("expected no log directory when logging is disabled, stat err=%v", err)
	}
}

func TestServerServiceSSHWithArgs_SessionLog(t *testing.T) {
	skipOnWindows(t)
	factory := func(alias string, _ []string) *exec.Cmd {
		return helperCommandFactory("session-output")(alias)
	}

	tests := []struct {
		name  string
		args  []string
		count int
	}{
		{name: "interactive with forward", args: []string{"-L", "8080:localhost:80"}, count: 1},
		{name: "forward only", args: []string{"-N", "-L", "8080:localhost:80"}, count: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv(SessionLogDirEnv, dir)
			svc := &serverService{
				logger:                zap.NewNop().Sugar(),
				serverRepository:      &mockServerRepository{},
				newSSHCommandWithArgs: factory,
			}
			if err := svc.SSHWithArgs("example", tt.args); err != nil {
				t.Fatalf("SSHWithArgs returned error: %v", err)
			}
			if logs := listLogs(t, dir); len(logs) != tt.count {
				t.Errorf("expected %d log files, got %v", tt.count, logs)
			}
		})
	}
}

func TestServerServiceSSH_SessionLogDirError(t *testing.T) {
	skipOnWindows(t)
	parent := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(parent, nil, 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	t.Setenv(SessionLogDirEnv, filepath.Join(parent, "logs"))

	repo := &mockServerRepository{}
	svc := &serverService{
		logger:           zap.NewNop().Sugar(),
		serverRepository: repo,
		newSSHCommand:    helperCommandFactory("session-output"),
	}
	err := svc.SSH("example")
	if err == nil || !strings.Contains(err.Error(), "session log") {
		t.Fatalf("expected session log error, got %v", err)
	}
	if repo.recordCalls != 0 {
		t.Errorf("expected no connection to be recorded, got %d", repo.recordCalls)
	}
}

func TestSessionLogDirExpandsTilde(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv(SessionLogDirEnv, "~/ssh-logs")

	got, err := sessionLogDir()
	if err != nil {
		t.Fatalf("sessionLogDir: %v", err)
	}
	if want := filepath.Join(home, "ssh-logs"); got != want {
		t.Errorf("expected %q, got %q", want, got)
	}
}

func TestSanitizeLogName(t *testing.T) {
	tests := map[string]string{
		"web-prod":       "web-prod",
		"user@host.com":  "user@host.com",
		"group/sub host": "group_sub_host",
		"../etc":         "_etc",
		"":               "unknown",
		"..":             "unknown",
	}
	for in, want := range tests {
		if got := sanitizeLogName(in); got != want {
			t.Errorf("sanitizeLogName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCreateSessionLogFileAvoidsCollision(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)

	names := make([]string, 0, 3)
	for range 3 {
		f, err := createSessionLogFile(dir, "srv", now)
		if err != nil {
			t.Fatalf("createSessionLogFile: %v", err)
		}
		names = append(names, filepath.Base(f.Name()))
		_ = f.Close()
	}
	want := []string{"srv_20261208_093000.log", "srv_20261208_093000_1.log", "srv_20261208_093000_2.log"}
	for i := range want {
		if names[i] != want[i] {
			t.Errorf("file %d: expected %q, got %q", i, want[i], names[i])
		}
	}
}
